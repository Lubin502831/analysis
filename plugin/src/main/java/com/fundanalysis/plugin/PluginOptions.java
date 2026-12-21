package com.fundanalysis.plugin;

import com.teamdev.jxbrowser.engine.Engine;
import org.eclipse.swt.widgets.Display;

import java.nio.file.Path;
import java.time.Duration;
import java.util.Objects;

/**
 * 插件配置。全部可选,通过 {@link #builder()} 构建。
 *
 * <p>未显式设置的项依次取 系统属性 → 环境变量 → 默认值:
 * <ul>
 *   <li>{@code fundanalysis.home} / {@code FUND_ANALYSIS_HOME}:数据目录
 *       (后端程序、config.yaml、data/、chromium-profile/、logs/),默认 {@code ~/.fund-analysis-plugin}</li>
 *   <li>{@code fundanalysis.license} / {@code FUND_JXBROWSER_LICENSE}:自建 JxBrowser 引擎的许可密钥</li>
 *   <li>{@code fundanalysis.chromiumDir}:自建引擎使用的 Chromium 目录(离线部署)</li>
 *   <li>{@code fundanalysis.embedInHost} / {@code FUND_ANALYSIS_EMBED_IN_HOST}:悬浮圆和功能面板是否嵌在宿主窗口内部,
 *       默认 true;设为 false 时退回为贴着宿主移动的无边框独立窗口</li>
 *   <li>{@code fundanalysis.layeredBall} / {@code FUND_ANALYSIS_LAYERED_BALL}:嵌入时是否把悬浮圆的垫片窗口设成分层窗口,
 *       默认 true(拖动悬浮圆时不迫使宿主内容重绘,宿主内容再重也不卡);个别宿主环境与分层子窗口有冲突时设为 false</li>
 * </ul>
 */
public final class PluginOptions {

    /** 页面实现工厂;在 SWT UI 线程之外调用,返回的页面随后按下述生命周期驱动 */
    @FunctionalInterface
    public interface PageFactory {
        /**
         * @param onCollapse 页面请求"收起为悬浮球"(在非 UI 线程回调)
         * @param onReady    页面已挂载(在非 UI 线程回调)
         * @param onDead     页面已不可用(在非 UI 线程回调)
         */
        WebPage create(Display display, PluginOptions options, Runnable onCollapse, Runnable onReady, Runnable onDead);
    }

    private static final String PROP_HOME = "fundanalysis.home";
    private static final String ENV_HOME = "FUND_ANALYSIS_HOME";
    private static final String PROP_LICENSE = "fundanalysis.license";
    private static final String ENV_LICENSE = "FUND_JXBROWSER_LICENSE";
    private static final String PROP_CHROMIUM_DIR = "fundanalysis.chromiumDir";
    private static final String PROP_EMBED = "fundanalysis.embedInHost";
    private static final String ENV_EMBED = "FUND_ANALYSIS_EMBED_IN_HOST";
    private static final String PROP_LAYERED_BALL = "fundanalysis.layeredBall";
    private static final String ENV_LAYERED_BALL = "FUND_ANALYSIS_LAYERED_BALL";

    private final Path home;
    private final Path backendExecutable;
    private final Engine engine;
    private final String licenseKey;
    private final Path chromiumDir;
    private final Path userDataDir;
    private final Duration backendStartTimeout;
    private final PageFactory pageFactory;
    private final boolean embedInHost;
    private final boolean layeredBall;

    private PluginOptions(Builder builder) {
        Path defaultHome = Path.of(System.getProperty("user.home"), ".fund-analysis-plugin");
        this.home = builder.home != null ? builder.home
                : Path.of(setting(PROP_HOME, ENV_HOME, defaultHome.toString()));
        this.backendExecutable = builder.backendExecutable;
        this.engine = builder.engine;
        this.licenseKey = builder.licenseKey != null ? builder.licenseKey : setting(PROP_LICENSE, ENV_LICENSE, null);
        this.chromiumDir = builder.chromiumDir != null ? builder.chromiumDir
                : optionalPath(setting(PROP_CHROMIUM_DIR, null, null));
        this.userDataDir = builder.userDataDir != null ? builder.userDataDir : home.resolve("chromium-profile");
        this.backendStartTimeout = builder.backendStartTimeout;
        this.pageFactory = builder.pageFactory;
        this.embedInHost = builder.embedInHost != null ? builder.embedInHost
                : enabled(setting(PROP_EMBED, ENV_EMBED, "true"));
        this.layeredBall = builder.layeredBall != null ? builder.layeredBall
                : enabled(setting(PROP_LAYERED_BALL, ENV_LAYERED_BALL, "true"));
    }

    /** 系统属性优先,其次环境变量,最后默认值 */
    private static String setting(String property, String environment, String fallback) {
        String value = System.getProperty(property);
        if (value == null || value.isBlank()) {
            value = environment == null ? null : System.getenv(environment);
        }
        return value == null || value.isBlank() ? fallback : value.trim();
    }

    /** 配置文本是否表示"开启":false、0、off、no 之外都算开启 */
    private static boolean enabled(String value) {
        return !(value.equalsIgnoreCase("false") || value.equals("0")
                || value.equalsIgnoreCase("off") || value.equalsIgnoreCase("no"));
    }

    private static Path optionalPath(String value) {
        return value == null ? null : Path.of(value);
    }

    public static Builder builder() {
        return new Builder();
    }

    /** 数据目录:后端程序、config.yaml、data/、日志等都在这里 */
    public Path home() {
        return home;
    }

    /** 显式指定的后端程序;为空时自动查找 */
    public Path backendExecutable() {
        return backendExecutable;
    }

    /** 宿主共享的 JxBrowser 引擎;为空时自建 */
    public Engine engine() {
        return engine;
    }

    /** 自建引擎的许可密钥;为空且没有复用宿主引擎时,功能面板会提示没有可用的许可 */
    public String licenseKey() {
        return licenseKey;
    }

    /** 自建引擎的 Chromium 目录;为空时用 JxBrowser 默认交付方式 */
    public Path chromiumDir() {
        return chromiumDir;
    }

    /** 自建引擎的用户数据目录 */
    public Path userDataDir() {
        return userDataDir;
    }

    /** 等待后端就绪的最长时间 */
    public Duration backendStartTimeout() {
        return backendStartTimeout;
    }

    public PageFactory pageFactory() {
        return pageFactory;
    }

    /** 悬浮圆和功能面板是否嵌在宿主窗口内部(默认是) */
    public boolean embedInHost() {
        return embedInHost;
    }

    /** 嵌入时是否把悬浮圆的垫片窗口设成分层窗口(默认是):拖动悬浮圆时不迫使宿主内容重绘 */
    public boolean isLayeredBall() {
        return layeredBall;
    }

    public static final class Builder {
        private Path home;
        private Path backendExecutable;
        private Engine engine;
        private String licenseKey;
        private Path chromiumDir;
        private Path userDataDir;
        private Duration backendStartTimeout = Duration.ofSeconds(30);
        private PageFactory pageFactory = JxBrowserPage::new;
        private Boolean embedInHost;
        private Boolean layeredBall;

        private Builder() {}

        /** 数据目录 */
        public Builder home(Path home) {
            this.home = Objects.requireNonNull(home);
            return this;
        }

        /** 指定后端程序(默认:数据目录下的 fund-analysis.exe,或 jar 内置的) */
        public Builder backendExecutable(Path executable) {
            this.backendExecutable = Objects.requireNonNull(executable);
            return this;
        }

        /**
         * 复用宿主已授权的 JxBrowser 引擎(推荐):与宿主共用 Chromium 进程和许可,无需单独的密钥。
         * 插件只关闭自己创建的 Browser,不会关闭该引擎。
         */
        public Builder engine(Engine engine) {
            this.engine = Objects.requireNonNull(engine);
            return this;
        }

        /** 自建引擎的许可密钥 */
        public Builder licenseKey(String licenseKey) {
            this.licenseKey = licenseKey;
            return this;
        }

        /** 自建引擎的 Chromium 目录 */
        public Builder chromiumDir(Path chromiumDir) {
            this.chromiumDir = Objects.requireNonNull(chromiumDir);
            return this;
        }

        /** 自建引擎的用户数据目录(默认:数据目录下的 chromium-profile) */
        public Builder userDataDir(Path userDataDir) {
            this.userDataDir = Objects.requireNonNull(userDataDir);
            return this;
        }

        /** 等待后端就绪的最长时间(默认 30 秒) */
        public Builder backendStartTimeout(Duration timeout) {
            this.backendStartTimeout = Objects.requireNonNull(timeout);
            return this;
        }

        /** 替换页面实现(测试或其他浏览器内核);默认 JxBrowser */
        public Builder pageFactory(PageFactory factory) {
            this.pageFactory = Objects.requireNonNull(factory);
            return this;
        }

        /**
         * 是否把悬浮圆和功能面板嵌在宿主窗口内部(默认是)。
         * 关掉后退回为贴着宿主移动的无边框独立窗口,功能相同,适合嵌入与个别宿主有冲突的场合。
         */
        public Builder embedInHost(boolean embed) {
            this.embedInHost = embed;
            return this;
        }

        /**
         * 嵌入时是否把悬浮圆的垫片窗口设成分层窗口(默认是)。
         * 开启时拖动悬浮圆不会迫使宿主内容重绘,宿主内容再重(大画布、图谱一类)也不卡;
         * 个别宿主环境与分层子窗口有冲突时关掉,退回普通子窗口。
         */
        public Builder layeredBall(boolean layered) {
            this.layeredBall = layered;
            return this;
        }

        public PluginOptions build() {
            return new PluginOptions(this);
        }
    }
}
