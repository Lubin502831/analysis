package com.fundanalysis.plugin;

import java.io.IOException;
import java.io.PrintWriter;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.StandardCopyOption;
import java.nio.file.StandardOpenOption;
import java.util.Date;
import java.util.logging.Level;

/**
 * 插件日志:同时写入宿主日志体系(System.Logger)与数据目录下的 logs/plugin.log。
 * 后端是独立进程,排查启动/退出问题时文件日志最直接。
 */
final class PluginLog {

    private static final System.Logger SYS = System.getLogger("com.fundanalysis.plugin");
    private static final long MAX_BYTES = 5L << 20;

    private static PrintWriter file;

    private PluginLog() {}

    /** 打开数据目录下的日志文件;超过 5MB 的旧日志轮转为 plugin.log.1 */
    static synchronized void init(Path home) {
        if (file != null) return;
        try {
            Path dir = home.resolve("logs");
            Files.createDirectories(dir);
            Path path = dir.resolve("plugin.log");
            if (Files.exists(path) && Files.size(path) > MAX_BYTES) {
                Files.move(path, dir.resolve("plugin.log.1"), StandardCopyOption.REPLACE_EXISTING);
            }
            file = new PrintWriter(Files.newBufferedWriter(path, StandardCharsets.UTF_8,
                    StandardOpenOption.CREATE, StandardOpenOption.APPEND), false);
        } catch (IOException e) {
            SYS.log(System.Logger.Level.WARNING, "无法创建插件日志文件", e);
        }
    }

    static void info(String format, Object... args) {
        log(System.Logger.Level.INFO, null, format, args);
    }

    static void warn(String format, Object... args) {
        log(System.Logger.Level.WARNING, null, format, args);
    }

    static void error(String format, Throwable cause, Object... args) {
        log(System.Logger.Level.ERROR, cause, format, args);
    }

    private static void log(System.Logger.Level level, Throwable cause, String format, Object... args) {
        String msg = format;
        if (args.length > 0) {
            try {
                msg = String.format(format, args);
            } catch (RuntimeException ignored) {
                // 格式串与参数不匹配时原样输出
            }
        }
        if (cause != null) {
            SYS.log(level, msg, cause);
        } else {
            SYS.log(level, msg);
        }
        synchronized (PluginLog.class) {
            if (file == null) return;
            file.printf("%1$tY-%1$tm-%1$td %1$tH:%1$tM:%1$tS [%2$-7s] %3$s%n", new Date(), level, msg);
            if (cause != null) {
                cause.printStackTrace(file);
            }
            if (level.getSeverity() >= System.Logger.Level.WARNING.getSeverity()) {
                file.flush();
            }
        }
    }

    static synchronized void flush() {
        if (file != null) {
            file.flush();
        }
    }

    static synchronized void close() {
        if (file != null) {
            file.close();
            file = null;
        }
    }
}
