package com.fundanalysis.plugin;

import java.io.BufferedReader;
import java.io.IOException;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.InetAddress;
import java.net.ServerSocket;
import java.net.URI;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.StandardCopyOption;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.time.Duration;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.HexFormat;
import java.util.List;
import java.util.Locale;
import java.util.concurrent.TimeUnit;

/**
 * Go 后端进程托管。
 *
 * <p>后端只监听 127.0.0.1 的随机端口;通过环境变量 {@code FUND_EXIT_ON_STDIN_CLOSE} 启用"stdin 关闭即优雅退出",
 * 插件关闭写端后端就收尾退出;宿主异常退出时管道被系统回收,同样触发,不会留下孤儿进程。
 */
final class BackendService {

    /** 后端不可用:找不到程序、启动失败、超时 */
    static final class BackendException extends Exception {
        private static final long serialVersionUID = 1L;

        BackendException(String message) {
            super(message);
        }

        BackendException(String message, Throwable cause) {
            super(message, cause);
        }
    }

    /** 非插件主动停止的退出(崩溃、被外部结束) */
    interface ExitListener {
        void onExit(int exitCode, long uptimeMillis);
    }

    private static final String ENV_LISTEN = "FUND_LISTEN";
    private static final String ENV_EXIT_ON_STDIN_CLOSE = "FUND_EXIT_ON_STDIN_CLOSE";
    private static final String EXE_NAME = isWindows() ? "fund-analysis.exe" : "fund-analysis";
    private static final String BUNDLED_CONFIG = "/config.default.yaml";
    /** 记录数据目录下的后端程序是不是本插件释放的(内容为释放时的内容摘要;更早的版本记的是文件大小) */
    private static final String RELEASE_MARK = ".bundled-backend";
    private static final int MAX_ATTEMPTS = 3;
    private static final int TAIL_LINES = 15;

    private final Path home;
    private final Path executableOverride;
    private final Duration startTimeout;
    private final ExitListener exitListener;
    private final Object lock = new Object();

    private Process process;
    private String baseUrl;
    private long startedAt;
    private volatile boolean stopping;

    BackendService(Path home, Path executableOverride, Duration startTimeout, ExitListener exitListener) {
        this.home = home;
        this.executableOverride = executableOverride;
        this.startTimeout = startTimeout;
        this.exitListener = exitListener;
    }

    /** 当前后端地址,未运行返回 null */
    String baseUrl() {
        synchronized (lock) {
            return process != null && process.isAlive() ? baseUrl : null;
        }
    }

    boolean isRunning() {
        return baseUrl() != null;
    }

    /**
     * 启动后端并等待就绪,返回形如 http://127.0.0.1:52341 的地址;已在运行时直接返回。
     */
    String start() throws BackendException {
        synchronized (lock) {
            if (process != null && process.isAlive()) {
                return baseUrl;
            }
            stopping = false;
            try {
                Files.createDirectories(home);
            } catch (IOException e) {
                throw new BackendException("无法创建数据目录: " + home, e);
            }
            Path exe = resolveExecutable();
            seedConfig();
            BackendException last = null;
            for (int attempt = 1; attempt <= MAX_ATTEMPTS; attempt++) {
                try {
                    int port = freePort();
                    Process started = launch(exe, port);
                    last = awaitReady(started, port);
                    if (last == null) {
                        process = started;
                        baseUrl = "http://127.0.0.1:" + port;
                        startedAt = System.currentTimeMillis();
                        monitor(started);
                        PluginLog.info("后端已就绪: %s", baseUrl);
                        return baseUrl;
                    }
                } catch (IOException e) {
                    throw new BackendException("无法启动后端程序: " + exe, e);
                }
            }
            throw last;
        }
    }

    /** 停止后端:先请求优雅退出,超时后强制结束 */
    void stop() {
        Process running;
        synchronized (lock) {
            stopping = true;
            running = process;
        }
        if (running == null) return;
        try {
            OutputStream stdin = running.getOutputStream();
            stdin.close(); // 关闭 stdin → 后端优雅退出
        } catch (IOException ignored) {
            // 管道已关闭
        }
        try {
            if (!running.waitFor(4, TimeUnit.SECONDS)) {
                running.destroy();
                if (!running.waitFor(2, TimeUnit.SECONDS)) {
                    running.destroyForcibly().waitFor(3, TimeUnit.SECONDS);
                }
                PluginLog.warn("后端未在超时内优雅退出,已强制结束");
            } else {
                PluginLog.info("后端已退出");
            }
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            running.destroyForcibly();
        } finally {
            synchronized (lock) {
                if (process == running) {
                    process = null;
                    baseUrl = null;
                }
            }
        }
    }

    private Process launch(Path exe, int port) throws IOException {
        ProcessBuilder pb = new ProcessBuilder(exe.toString());
        pb.directory(home.toFile());
        pb.environment().put(ENV_LISTEN, "127.0.0.1:" + port);
        pb.environment().put(ENV_EXIT_ON_STDIN_CLOSE, "1");
        Process started = pb.start();
        pump(started.getInputStream(), "stdout");
        pump(started.getErrorStream(), "stderr");
        return started;
    }

    /** 轮询 /api/settings 直到返回 200;就绪返回 null,否则返回失败原因(进程提前结束或超时) */
    private BackendException awaitReady(Process started, int port) {
        String url = "http://127.0.0.1:" + port;
        long deadline = System.nanoTime() + startTimeout.toNanos();
        while (System.nanoTime() < deadline) {
            if (!started.isAlive()) {
                String tailText = String.join(System.lineSeparator(), tailSnapshot());
                PluginLog.warn("后端启动后即退出(退出码 %d),最近输出:%n%s", started.exitValue(), tailText);
                return new BackendException("研判服务启动后即退出(退出码 " + started.exitValue()
                        + "),详情见数据目录下的 logs/plugin.log",
                        new IllegalStateException(tailText));
            }
            if (probe(url)) {
                return null;
            }
            try {
                Thread.sleep(100);
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
                return new BackendException("等待研判服务启动时被中断");
            }
        }
        destroy(started);
        return new BackendException("研判服务启动超时(" + startTimeout.toSeconds() + " 秒内未就绪)");
    }

    private void destroy(Process started) {
        started.destroy();
        try {
            if (!started.waitFor(2, TimeUnit.SECONDS)) {
                started.destroyForcibly();
            }
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            started.destroyForcibly();
        }
    }

    private static boolean probe(String baseUrl) {
        HttpURLConnection conn = null;
        try {
            conn = (HttpURLConnection) URI.create(baseUrl + "/api/settings").toURL().openConnection();
            conn.setConnectTimeout(500);
            conn.setReadTimeout(1500);
            conn.setRequestMethod("GET");
            return conn.getResponseCode() == 200;
        } catch (IOException e) {
            return false;
        } finally {
            if (conn != null) {
                conn.disconnect();
            }
        }
    }

    private static int freePort() throws IOException {
        try (ServerSocket socket = new ServerSocket(0, 1, InetAddress.getByName("127.0.0.1"))) {
            return socket.getLocalPort();
        }
    }

    /** 进程退出后通知;插件主动 stop() 不通知 */
    private void monitor(Process started) {
        Thread thread = new Thread(null, () -> {
            int code;
            try {
                code = started.waitFor();
            } catch (InterruptedException e) {
                return;
            }
            boolean expected;
            long uptime;
            synchronized (lock) {
                expected = stopping;
                uptime = System.currentTimeMillis() - startedAt;
                if (process == started) {
                    process = null;
                    baseUrl = null;
                }
            }
            if (!expected) {
                exitListener.onExit(code, uptime);
            }
        }, "fund-backend-monitor");
        thread.setDaemon(true);
        thread.start();
    }

    // ---------- 输出与日志 ----------

    private final ArrayDeque<String> tail = new ArrayDeque<>();

    private List<String> tailSnapshot() {
        synchronized (tail) {
            return new ArrayList<>(tail);
        }
    }

    private void pump(InputStream stream, String name) {
        Thread thread = new Thread(null, () -> {
            try (BufferedReader reader = new BufferedReader(
                    new InputStreamReader(stream, StandardCharsets.UTF_8))) {
                String line;
                while ((line = reader.readLine()) != null) {
                    PluginLog.info("[backend] %s", line);
                    synchronized (tail) {
                        tail.addLast(line);
                        while (tail.size() > TAIL_LINES) {
                            tail.removeFirst();
                        }
                    }
                }
            } catch (IOException ignored) {
                // 进程结束时流关闭
            }
        }, "fund-backend-" + name);
        thread.setDaemon(true);
        thread.start();
    }

    // ---------- 程序定位与配置初始化 ----------

    /**
     * 后端程序位置:显式指定 → jar 内置(解压到数据目录)→ 数据目录下现成的程序。
     */
    private Path resolveExecutable() throws BackendException {
        if (executableOverride != null) {
            if (Files.isRegularFile(executableOverride)) {
                return executableOverride;
            }
            throw new BackendException("指定的后端程序不存在: " + executableOverride);
        }
        Path target = home.resolve(EXE_NAME);
        Path bundled = extractBundled(target);
        if (bundled != null) {
            return bundled;
        }
        if (Files.isRegularFile(target)) {
            return target;
        }
        throw new BackendException("未找到后端程序 " + EXE_NAME + ",请将其放到 " + home
                + " 下(或通过 PluginOptions.backendExecutable 指定)");
    }

    /**
     * jar 内置了后端时释放到 target。数据目录下已有程序时分三种情况:
     * 与内置版本是同一个程序,直接用;不是本插件释放的(例如独立运行版的目录),原样使用、不覆盖;
     * 本插件早先释放的旧版本,替换成内置版本,保证插件升级后用的是配套的后端。
     *
     * <p>是不是同一个程序按内容摘要判断,不能只看大小:两次编译出来的后端常常一样大、内容却不同,
     * 只比大小的话插件升级了却还在跑旧后端。
     */
    private Path extractBundled(Path target) throws BackendException {
        String resource = "/native/" + platform() + "/" + EXE_NAME;
        try {
            URL url = BackendService.class.getResource(resource);
            if (url == null) {
                return null;
            }
            String bundledDigest;
            try (InputStream in = url.openStream()) {
                bundledDigest = digest(in);
            }
            if (Files.isRegularFile(target)) {
                boolean same;
                try (InputStream in = Files.newInputStream(target)) {
                    same = bundledDigest.equals(digest(in));
                }
                if (same) {
                    return target;
                }
                if (!releasedHere(target)) {
                    PluginLog.info("数据目录下已有后端程序,直接使用: %s", target);
                    return target;
                }
                PluginLog.info("数据目录下的后端程序是早先释放的旧版本,换成插件内置的版本: %s", target);
            }
            Files.createDirectories(target.getParent());
            try (InputStream in = url.openStream()) {
                try {
                    Files.copy(in, target, StandardCopyOption.REPLACE_EXISTING);
                } catch (IOException e) {
                    // 目标被占用(例如另一实例正在运行)时沿用现有文件
                    if (!Files.isRegularFile(target)) {
                        throw e;
                    }
                    PluginLog.warn("后端程序被占用,沿用现有文件: %s", target);
                    return target;
                }
                markReleased(bundledDigest);
                PluginLog.info("已释放内置后端程序: %s", target);
                return target;
            }
        } catch (IOException e) {
            throw new BackendException("释放内置后端程序失败: " + target, e);
        }
    }

    /**
     * 数据目录下现有的程序是不是本插件早先释放的:标记文件里记着释放时的内容摘要。
     * 更早的插件版本在标记里记的是文件大小,那种标记还按大小认。
     */
    private boolean releasedHere(Path target) {
        Path mark = home.resolve(RELEASE_MARK);
        if (!Files.isRegularFile(mark)) {
            return false;
        }
        String recorded;
        try {
            recorded = Files.readString(mark).trim();
            if (recorded.matches("\\d{1,18}")) { // 摘要是 64 位十六进制,不会整串都是这么短的数字
                return Long.parseLong(recorded) == Files.size(target);
            }
        } catch (IOException | NumberFormatException e) {
            return false;
        }
        return recorded.matches("[0-9a-f]{64}");
    }

    private void markReleased(String bundledDigest) {
        try {
            Files.writeString(home.resolve(RELEASE_MARK), bundledDigest);
        } catch (IOException e) {
            // 记不下标记只影响以后升级时能否替换,不影响本次运行
            PluginLog.warn("写入后端程序标记失败: %s", e.toString());
        }
    }

    /** 内容摘要(SHA-256,十六进制小写):判断两个文件是不是同一个程序用 */
    private static String digest(InputStream in) throws IOException {
        try {
            MessageDigest sha = MessageDigest.getInstance("SHA-256");
            byte[] buffer = new byte[1 << 16];
            for (int n; (n = in.read(buffer)) != -1; ) {
                sha.update(buffer, 0, n);
            }
            return HexFormat.of().formatHex(sha.digest());
        } catch (NoSuchAlgorithmException e) {
            throw new IllegalStateException("JDK 没有 SHA-256", e);
        }
    }

    /** 数据目录没有 config.yaml 时,用 jar 内置的默认配置生成一份 */
    private void seedConfig() {
        Path config = home.resolve("config.yaml");
        if (Files.exists(config)) {
            return;
        }
        try (InputStream in = BackendService.class.getResourceAsStream(BUNDLED_CONFIG)) {
            if (in == null) {
                return;
            }
            Files.copy(in, config, StandardCopyOption.REPLACE_EXISTING);
            PluginLog.info("已生成默认配置: %s", config);
        } catch (IOException e) {
            PluginLog.warn("生成默认配置失败: %s", e.toString());
        }
    }

    private static boolean isWindows() {
        return System.getProperty("os.name", "").toLowerCase(Locale.ROOT).startsWith("windows");
    }

    /** jar 内置资源的平台目录名,例如 windows-x64 */
    private static String platform() {
        String os = System.getProperty("os.name", "").toLowerCase(Locale.ROOT);
        String arch = System.getProperty("os.arch", "");
        String osPart = os.startsWith("windows") ? "windows"
                : os.contains("mac") ? "macos"
                : os.contains("linux") ? "linux" : os;
        String archPart = switch (arch) {
            case "amd64", "x86_64" -> "x64";
            case "aarch64", "arm64" -> "arm64";
            default -> arch;
        };
        return osPart + "-" + archPart;
    }
}
