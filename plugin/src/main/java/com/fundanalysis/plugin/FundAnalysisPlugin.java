package com.fundanalysis.plugin;

import com.teamdev.jxbrowser.engine.LicenseException;
import com.teamdev.jxbrowser.engine.NoLicenseException;
import org.eclipse.swt.SWT;
import org.eclipse.swt.SWTException;
import org.eclipse.swt.widgets.Control;
import org.eclipse.swt.widgets.Display;
import org.eclipse.swt.widgets.Shell;

import java.io.IOException;
import java.math.BigDecimal;
import java.time.LocalDateTime;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Objects;
import java.util.Queue;
import java.util.Set;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.ConcurrentLinkedQueue;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.RejectedExecutionException;

/**
 * 资金流水智能研判 · 桌面插件(SWT + JxBrowser)。
 *
 * <p>在宿主窗口里只显示一个可拖动的悬浮圆;点击后功能页面贴着悬浮球展开,
 * 嵌在宿主窗口内部(不是另开一个窗口),收起后页面状态保留。
 * 后端(Go)作为本地服务随插件启停,只监听 127.0.0.1。
 *
 * <p>插件只负责 AI 研判,不提供案件管理,页面上也没有上传入口:
 * 案件、流水、人员这些数据都由主程序提供。
 * 案件经 {@link #setCase} / {@link #openCase} 交给插件;流水经 {@link #setTransactions} 等交给插件;
 * 人员档案经 {@link #setPersons} 等交给插件。插件把它们送进研判服务。
 * 主程序还没有交案件时,页面提示先在主程序里打开案件。
 *
 * <pre>{@code
 * // 方式一:复用宿主已授权的 JxBrowser 引擎(推荐)
 * FundAnalysisPlugin plugin = FundAnalysisPlugin.attach(
 *         SwtWindow.getInstance().getShell(),
 *         PluginOptions.builder().engine(JxBrowserManager.getInstance().getEngine()).build());
 *
 * // 方式二:自建引擎,仅需宿主窗口
 * FundAnalysisPlugin plugin = FundAnalysisPlugin.attach(shell);
 *
 * // 主程序打开(或切换)案件:交流水、交人员、交案件
 * plugin.setTransactions("AJ-2024-0311", rows);
 * plugin.setPersons("AJ-2024-0311", persons);
 * plugin.setCase(new FundAnalysisPlugin.CaseInfo("AJ-2024-0311", "2024-0311 涉赌资金专案", "A440100031100000001", null));
 *
 * // 宿主退出时
 * plugin.dispose();
 * }</pre>
 *
 * <p>公开方法可从任意线程调用;宿主窗口关闭时插件自动释放。
 */
public final class FundAnalysisPlugin {

    /**
     * 宿主提供给插件的案件。插件里不提供案件管理,案件只来自宿主。
     *
     * @param id     宿主中案件的唯一标识(必填)。同一案件再次交给插件时,沿用之前的流水、报告和问答
     * @param name   显示名称;为空时依次改用 {@code number}、{@code id}
     * @param number 案件编号,可为空
     * @param note   备注,可为空
     */
    public record CaseInfo(String id, String name, String number, String note) {

        public CaseInfo {
            Objects.requireNonNull(id, "案件标识");
            id = id.trim();
            if (id.isEmpty()) {
                throw new IllegalArgumentException("案件标识不能为空");
            }
            name = trimmed(name);
            number = trimmed(number);
            note = trimmed(note);
        }

        private static String trimmed(String value) {
            return value == null ? "" : value.trim();
        }
    }

    /**
     * 主程序提供给插件的一笔流水。
     *
     * <p>交易时间、收支方向、金额必填,其余都可以省略。用 {@link #builder} 构造:
     * <pre>{@code
     * TransactionInfo row = TransactionInfo.builder(time, "支出", new BigDecimal("1200.50"))
     *         .ownAccount("6222021234567890123").ownName("张三")
     *         .counterName("李四").summary("转账").build();
     * }</pre>
     *
     * @param time           交易时间(本地时区,不带时区信息;精确到秒)
     * @param direction      收支方向:in / out,或 收、支、收入、支出、转入、转出、贷、借 等流水里的常见写法
     * @param amount         交易金额,不能为 0;带符号时取绝对值,收支由 direction 表达
     * @param balance        交易后余额,可为空
     * @param ownAccount     本方账号/卡号
     * @param ownName        本方户名。同一户名的流水在页面上归成同一个「流水来源」;为空时归到「主程序提供的流水」
     * @param counterName    对手户名
     * @param counterAccount 对方账号
     * @param counterBank    对方开户行
     * @param summary        摘要/交易类型
     * @param channel        交易渠道
     * @param ref            交易流水号
     * @param raw            原始记录(可选,检索用)
     */
    public record TransactionInfo(LocalDateTime time, String direction, BigDecimal amount, BigDecimal balance,
            String ownAccount, String ownName, String counterName, String counterAccount, String counterBank,
            String summary, String channel, String ref, String raw) {

        public TransactionInfo {
            Objects.requireNonNull(time, "交易时间");
            Objects.requireNonNull(direction, "收支方向");
            Objects.requireNonNull(amount, "交易金额");
            direction = direction.trim();
            if (direction.isEmpty()) {
                throw new IllegalArgumentException("收支方向不能为空");
            }
            if (amount.signum() == 0) {
                throw new IllegalArgumentException("交易金额不能为 0");
            }
            ownAccount = trimmed(ownAccount);
            ownName = trimmed(ownName);
            counterName = trimmed(counterName);
            counterAccount = trimmed(counterAccount);
            counterBank = trimmed(counterBank);
            summary = trimmed(summary);
            channel = trimmed(channel);
            ref = trimmed(ref);
            raw = trimmed(raw);
        }

        private static String trimmed(String value) {
            return value == null ? "" : value.trim();
        }

        /** 必填三项之后,其余字段按需设置 */
        public static Builder builder(LocalDateTime time, String direction, BigDecimal amount) {
            return new Builder(time, direction, amount);
        }

        public static final class Builder {
            private final LocalDateTime time;
            private final String direction;
            private final BigDecimal amount;
            private BigDecimal balance;
            private String ownAccount;
            private String ownName;
            private String counterName;
            private String counterAccount;
            private String counterBank;
            private String summary;
            private String channel;
            private String ref;
            private String raw;

            private Builder(LocalDateTime time, String direction, BigDecimal amount) {
                this.time = time;
                this.direction = direction;
                this.amount = amount;
            }

            /** 本方账号/卡号 */
            public Builder ownAccount(String account) {
                this.ownAccount = account;
                return this;
            }

            /** 本方户名(同一户名的流水归成同一个流水来源) */
            public Builder ownName(String name) {
                this.ownName = name;
                return this;
            }

            /** 对手户名 */
            public Builder counterName(String name) {
                this.counterName = name;
                return this;
            }

            /** 对方账号 */
            public Builder counterAccount(String account) {
                this.counterAccount = account;
                return this;
            }

            /** 对方开户行 */
            public Builder counterBank(String bank) {
                this.counterBank = bank;
                return this;
            }

            /** 交易后余额 */
            public Builder balance(BigDecimal balance) {
                this.balance = balance;
                return this;
            }

            /** 摘要/交易类型 */
            public Builder summary(String summary) {
                this.summary = summary;
                return this;
            }

            /** 交易渠道 */
            public Builder channel(String channel) {
                this.channel = channel;
                return this;
            }

            /** 交易流水号 */
            public Builder ref(String ref) {
                this.ref = ref;
                return this;
            }

            /** 原始记录(可选,检索用) */
            public Builder raw(String raw) {
                this.raw = raw;
                return this;
            }

            public TransactionInfo build() {
                return new TransactionInfo(time, direction, amount, balance, ownAccount, ownName, counterName,
                        counterAccount, counterBank, summary, channel, ref, raw);
            }
        }
    }

    /**
     * 人员的一条属性。类型只能是下面这几个常量之一;电话可以带细分(手机、座机),不带时由研判服务按号码形态判断。
     *
     * @param kind  属性类型:{@link #PHONE}、{@link #ADDRESS}、{@link #EMPLOYER}、{@link #EMAIL}、
     *              {@link #BIRTH}、{@link #ID_TYPE} 或 {@link #OTHER}
     * @param value 属性值,不能为空
     * @param vtype 电话细分:{@code mobile}(手机)、{@code tel}(座机)、{@code other};其他类型不用填
     */
    public record PersonAttr(String kind, String value, String vtype) {
        /** 电话 */
        public static final String PHONE = "phone";
        /** 住址 */
        public static final String ADDRESS = "address";
        /** 工作单位 */
        public static final String EMPLOYER = "employer";
        /** 邮箱 */
        public static final String EMAIL = "email";
        /** 出生日期 */
        public static final String BIRTH = "birth";
        /** 证照类型(身份证、护照 等) */
        public static final String ID_TYPE = "id_type";
        /** 其他 */
        public static final String OTHER = "other";

        private static final Set<String> KINDS =
                Set.of(PHONE, ADDRESS, EMPLOYER, EMAIL, BIRTH, ID_TYPE, OTHER);

        public PersonAttr {
            Objects.requireNonNull(kind, "属性类型");
            Objects.requireNonNull(value, "属性值");
            kind = kind.trim().toLowerCase(Locale.ROOT);
            if (kind.isEmpty()) {
                kind = OTHER;
            }
            if (!KINDS.contains(kind)) {
                throw new IllegalArgumentException("属性类型无效: " + kind + ",应为 phone/address/employer/email/birth/id_type/other");
            }
            value = value.trim();
            if (value.isEmpty()) {
                throw new IllegalArgumentException("属性值不能为空");
            }
            vtype = vtype == null || vtype.isBlank() ? "" : vtype.trim().toLowerCase(Locale.ROOT);
        }

        /** 不带细分的属性 */
        public static PersonAttr of(String kind, String value) {
            return new PersonAttr(kind, value, null);
        }
    }

    /**
     * 主程序交给插件的一条人员信息。用 builder 构造,姓名必填,其余按需设置:
     *
     * <pre>{@code
     * PersonInfo p = PersonInfo.builder("陈志强").idNo("440100199001011234")
     *         .phone("13800138000").phone("020-88889999")   // 一个人可以有多个电话、多个住址
     *         .address("广州市天河区某某路 1 号").employer("某某贸易有限公司")
     *         .attr("other", "备注:案发前已离职")
     *         .build();
     * }</pre>
     *
     * 同一个人可以分几次交(例如先交了姓名和电话,后来才交到证照号码):研判服务按
     * “证照号码优先、其次同名”把几次交来的信息并到同一个人上,重复的属性不会存两遍。
     *
     * @param name  姓名
     * @param idNo  证照号码(身份证、护照 等),可为空
     * @param attrs 属性(电话、住址、单位、邮箱 等)
     */
    public record PersonInfo(String name, String idNo, List<PersonAttr> attrs) {

        public PersonInfo {
            Objects.requireNonNull(name, "姓名");
            name = name.trim();
            if (name.isEmpty()) {
                throw new IllegalArgumentException("姓名不能为空");
            }
            idNo = idNo == null ? "" : idNo.trim();
            attrs = attrs == null ? List.of() : List.copyOf(attrs);
        }

        /** 姓名必填,其余在 builder 里按需设置 */
        public static Builder builder(String name) {
            return new Builder(name);
        }

        public static final class Builder {
            private final String name;
            private String idNo = "";
            private final List<PersonAttr> attrs = new ArrayList<>();

            private Builder(String name) {
                this.name = name;
            }

            /** 证照号码 */
            public Builder idNo(String idNo) {
                this.idNo = idNo;
                return this;
            }

            /** 电话(手机或座机);可以调用多次 */
            public Builder phone(String phone) {
                return attr(PersonAttr.PHONE, phone);
            }

            /** 住址;可以调用多次 */
            public Builder address(String address) {
                return attr(PersonAttr.ADDRESS, address);
            }

            /** 工作单位 */
            public Builder employer(String employer) {
                return attr(PersonAttr.EMPLOYER, employer);
            }

            /** 邮箱 */
            public Builder email(String email) {
                return attr(PersonAttr.EMAIL, email);
            }

            /** 出生日期 */
            public Builder birth(String birth) {
                return attr(PersonAttr.BIRTH, birth);
            }

            /** 证照类型(身份证、护照 等) */
            public Builder idType(String idType) {
                return attr(PersonAttr.ID_TYPE, idType);
            }

            /** 其他信息 */
            public Builder other(String value) {
                return attr(PersonAttr.OTHER, value);
            }

            /** 任意类型的属性,类型取值见 {@link PersonAttr} */
            public Builder attr(String kind, String value) {
                attrs.add(PersonAttr.of(kind, value));
                return this;
            }

            public PersonInfo build() {
                return new PersonInfo(name, idNo, attrs);
            }
        }
    }

    /** 流水没能完整入库;{@link #accepted()} 是失败前已经入库的笔数 */
    public static final class ImportException extends Exception {
        private static final long serialVersionUID = 1L;

        private final long accepted;

        ImportException(String message, long accepted, Throwable cause) {
            super(message, cause);
            this.accepted = accepted;
        }

        /** 失败前已经入库的笔数 */
        public long accepted() {
            return accepted;
        }
    }

    /** 插件状态回调,均在 SWT UI 线程 */
    public interface Listener {
        /** 功能页面展开且已就绪 */
        default void onExpanded() {}
        /** 功能页面收起为悬浮球 */
        default void onCollapsed() {}
        /** 页面或后端启动失败,已向用户展示错误 */
        default void onError(String message) {}
    }

    private static final int READY_TIMEOUT_MS = 20_000;
    private static final int MAX_QUICK_RESTARTS = 3;
    private static final long QUICK_EXIT_MILLIS = 10_000;
    /** 页面地址:embed=1 让页面一加载就知道自己是嵌在插件里的(桥接对象可能稍后才注入) */
    private static final String PAGE_PATH = "/?embed=1";
    private static final String LOADING_START = "正在启动资金研判服务…";
    private static final String LOADING_CASE = "正在打开案件…";
    private static final String LOADING_TRANSACTIONS = "流水已更新,正在刷新…";
    private static final String LOADING_PERSONS = "人员信息已更新,正在刷新…";
    private static final String LOADING_RECOVER = "研判服务意外退出,正在恢复…";

    /**
     * 主程序提供的一类数据:进度和出错时怎么称呼、怎么计数。
     * {@link #DATA} 用在还不知道是哪类数据就失败了的场合。
     */
    private record DataKind(String label, String unit) {}

    private static final DataKind TRANSACTIONS = new DataKind("流水", "笔");
    private static final DataKind PERSONS = new DataKind("人员信息", "人");
    private static final DataKind DATA = new DataKind("数据", "条");
    /** 一批最多送多少笔:批小一点,页面能穿插读取,进度也更新得勤 */
    private static final int IMPORT_BATCH_ROWS = 2000;
    /** 各户名手里攒着没发的流水合计超过这个数时,先把攒得最多的那一户发出去 */
    private static final int IMPORT_BUFFER_LIMIT = 20_000;
    /** 进度遮罩的更新间隔 */
    private static final long PROGRESS_INTERVAL_NANOS = 150_000_000L;

    private final Shell host;
    private final Display display;
    private final PluginOptions options;
    private final ExecutorService worker;
    /** 主程序每次交流水都在这个线程上排队,由它分批送进后端 */
    private final ExecutorService importer;
    private final BackendService backend;
    private final List<Listener> listeners = new CopyOnWriteArrayList<>();
    private final Thread shutdownHook;
    private final org.eclipse.swt.widgets.Listener hostDisposeListener = event -> dispose();
    /** 排着队还没开始入库的案件标识(先来先入库) */
    private final Queue<String> importQueue = new ConcurrentLinkedQueue<>();
    private final Set<CompletableFuture<?>> pendingImports = ConcurrentHashMap.newKeySet();

    // 以下状态只在 UI 线程读写,除标注 volatile 或另有说明的外
    private volatile boolean disposed;
    private volatile boolean expanded;
    private volatile FunctionPanel panel;
    private volatile WebPage page;
    /** 宿主当前交给插件的案件;null 表示还没有案件(任意线程可读) */
    private volatile CaseInfo caseInfo;
    /** 已有页面需要重新加载的原因(也是加载遮罩上的文字);null 表示不需要重新加载 */
    private volatile String reloadReason;
    /** 正在入库的案件标识;没有入库任务时为 null(入库线程写,UI 线程读) */
    private volatile String importingCase;
    /** 最近一次报告的入库进度文字(给加载遮罩用) */
    private volatile String importProgress = "正在接收主程序提供的流水…";
    /** 与后端之间的流水传送通道;第一次交流水时才建立(入库线程建,UI 线程在释放时关) */
    private volatile HostDataClient hostData;
    /** 上次更新进度遮罩的时刻(只在入库线程上读写) */
    private long lastProgressNanos;
    private OverlayLayer layer;
    private FloatingBall ball;
    private Control pageControl;
    private boolean ballVisible = true;
    private boolean starting;
    private boolean awaitingReady;
    private boolean focusPageWhenShown;
    private int quickRestarts;
    /** 第几次加载页面:加载超时的兜底只对它对应的那一次有效 */
    private int loadSerial;

    private FundAnalysisPlugin(Shell host, PluginOptions options) {
        this.host = host;
        this.display = host.getDisplay();
        this.options = options;
        this.worker = Executors.newSingleThreadExecutor(runnable -> {
            Thread thread = new Thread(runnable, "fund-analysis-plugin");
            thread.setDaemon(true);
            return thread;
        });
        this.importer = Executors.newSingleThreadExecutor(runnable -> {
            Thread thread = new Thread(runnable, "fund-analysis-importer");
            thread.setDaemon(true);
            return thread;
        });
        this.backend = new BackendService(options.home(), options.backendExecutable(),
                options.backendStartTimeout(), this::onBackendExited);
        this.shutdownHook = new Thread(this::stopBackendQuietly, "fund-analysis-plugin-shutdown");
    }

    /** 用默认配置把插件挂到宿主窗口上(须在宿主 Display 存活期间调用) */
    public static FundAnalysisPlugin attach(Shell hostShell) {
        return attach(hostShell, PluginOptions.builder().build());
    }

    /** 把插件挂到宿主窗口上并显示悬浮圆;须在宿主 Display 存活期间调用 */
    public static FundAnalysisPlugin attach(Shell hostShell, PluginOptions options) {
        Objects.requireNonNull(hostShell, "hostShell");
        Objects.requireNonNull(options, "options");
        if (hostShell.isDisposed()) {
            throw new IllegalArgumentException("hostShell 已释放");
        }
        FundAnalysisPlugin plugin = new FundAnalysisPlugin(hostShell, options);
        Ui.sync(hostShell.getDisplay(), plugin::start);
        return plugin;
    }

    private void start() {
        PluginLog.init(options.home());
        PluginLog.info("插件已挂载,数据目录: %s", options.home());
        layer = new OverlayLayer(host, options.embedInHost());
        layer.setOnHostResized(this::refitPanel);
        // 悬浮圆会被人来回拖:垫片窗口设成分层窗口,拖动时不迫使宿主内容重绘(宿主内容重绘得慢时球会明显滞后)
        ball = new FloatingBall(host, layer.createWindow(SWT.NO_TRIM, options.isLayeredBall()),
                this::toggleFromBall, this::onBallDragged, this::dispose);
        ball.setVisible(ballVisible);
        host.addListener(SWT.Dispose, hostDisposeListener);
        Runtime.getRuntime().addShutdownHook(shutdownHook);
    }

    // ---------- 对外 API ----------

    /** 展开功能页面;首次展开时启动后端并创建页面 */
    public void expand() {
        onUi(() -> expandInternal(false));
    }

    /** 收起为悬浮球,页面状态保留 */
    public void collapse() {
        onUi(this::collapseInternal);
    }

    /** 展开 ⇄ 收起 */
    public void toggle() {
        onUi(this::toggleInternal);
    }

    /** 功能页面当前是否展开(任意线程可读) */
    public boolean isExpanded() {
        return !disposed && expanded;
    }

    /** 悬浮圆是否可见。展开期间悬浮球同样显示,再点一次即收起 */
    public boolean isBallVisible() {
        return ballVisible;
    }

    /** 设置悬浮圆可见性;隐藏后只能通过页面里的「收起」按钮或 {@link #collapse()} 收起 */
    public void setBallVisible(boolean visible) {
        onUi(() -> {
            ballVisible = visible;
            ball.setVisible(visible);
        });
    }

    /** 当前后端地址(形如 http://127.0.0.1:52341),未运行返回 null */
    public String getBaseUrl() {
        return backend.baseUrl();
    }

    /**
     * 主程序把案件交给插件:之后展开的就是这个案件的研判页面。
     * 页面正展开着时立即换成新案件;传 null 表示没有案件,页面会提示先在主程序里打开案件。
     */
    public void setCase(CaseInfo info) {
        onUi(() -> applyCase(info));
    }

    /** 主程序把案件交给插件并展开研判页面(主程序里打开某个案件、或用户点「资金研判」时调用);键盘焦点进入页面 */
    public void openCase(CaseInfo info) {
        onUi(() -> {
            applyCase(info);
            expandInternal(true);
        });
    }

    /** 宿主当前交给插件的案件;还没有案件时返回 null */
    public CaseInfo getCase() {
        return caseInfo;
    }

    /**
     * 主程序把某个案件的流水交给插件(全量替换):主程序先前交给这个案件的流水全部换成这批。
     * 传空集合等于 {@link #clearTransactions}。
     *
     * <p>异步执行:方法立即返回,流水在后台分批送进研判服务(研判服务没在运行时顺带启动它)。
     * 案件不必先经 {@link #setCase} 交来——可以先把流水交来,之后打开案件时直接可用。
     * 页面正展开着、且入库的就是当前案件时,先显示接收进度,入库完成后页面自动刷新;
     * 没有展开时,下次展开显示的就是最新数据。
     *
     * @param caseId       案件标识(与 {@link CaseInfo#id()} 一致)
     * @param transactions 该案件的全部流水;可以在调用线程上边取边给(插件按批消费,不会一次读完)
     * @return 入库完成后得到案件里现有的流水总笔数;
     *         失败时以 {@link ImportException} 结束,它带有失败前已入库的笔数
     */
    public CompletableFuture<Long> setTransactions(String caseId, Iterable<TransactionInfo> transactions) {
        return importTransactions(caseId, true, transactions);
    }

    /**
     * 主程序往某个案件里追加流水(保留已有的)。参数与返回值同 {@link #setTransactions}。
     * 追加不按流水号去重:同一条流水追加两次,案件里就有两笔。
     */
    public CompletableFuture<Long> addTransactions(String caseId, Iterable<TransactionInfo> transactions) {
        return importTransactions(caseId, false, transactions);
    }

    /** 主程序清掉交给某个案件的全部流水(例如案件里的数据被删除后重新同步);异步,失败时以 {@link ImportException} 结束 */
    public CompletableFuture<Void> clearTransactions(String caseId) {
        String id = requireCaseId(caseId);
        return enqueue(id, this::clearOnImporter);
    }

    /**
     * 主程序把某个案件的人员档案交给插件(全量替换):主程序先前交给这个案件的人员全部换成这批。
     * 传空集合等于 {@link #clearPersons}。
     *
     * <p>用法和 {@link #setTransactions} 一致:异步执行、不阻塞调用线程,按批送进研判服务;
     * 页面正展开着、且入库的就是当前案件时,先显示接收进度,入库完成后页面自动刷新。
     *
     * @param caseId  案件标识(与 {@link CaseInfo#id()} 一致)
     * @param persons 这个案件的人员;可以在调用线程上边取边给
     * @return 入库完成后得到案件里现有的人员总数;失败时以 {@link ImportException} 结束
     */
    public CompletableFuture<Long> setPersons(String caseId, Iterable<PersonInfo> persons) {
        return importPersons(caseId, true, persons);
    }

    /**
     * 主程序往某个案件里追加人员(已有的保留)。同一个人分几次交时,
     * 研判服务按“证照号码优先、其次同名”并到同一个人上,重复的属性不会存两遍。
     * 参数与返回值同 {@link #setPersons}。
     */
    public CompletableFuture<Long> addPersons(String caseId, Iterable<PersonInfo> persons) {
        return importPersons(caseId, false, persons);
    }

    /** 主程序清掉交给某个案件的全部人员;异步,失败时以 {@link ImportException} 结束 */
    public CompletableFuture<Void> clearPersons(String caseId) {
        String id = requireCaseId(caseId);
        return enqueue(id, this::clearPersonsOnImporter);
    }

    public void addListener(Listener listener) {
        listeners.add(Objects.requireNonNull(listener));
    }

    public void removeListener(Listener listener) {
        listeners.remove(listener);
    }

    public boolean isDisposed() {
        return disposed;
    }

    /**
     * 释放插件:关闭悬浮圆与功能面板,停止后端。宿主窗口关闭时会自动调用;
     * 在 UI 线程调用最稳妥,其他线程调用会阻塞到 UI 线程处理完成。
     * 还没完成的流水入库随之中止,对应的 Future 以异常结束。
     */
    public void dispose() {
        if (display.isDisposed() || Ui.isUiThread(display)) {
            disposeInternal();
            return;
        }
        try {
            display.syncExec(this::disposeInternal);
        } catch (SWTException e) {
            disposeInternal(); // 等待期间 Display 被关闭:窗口已随之销毁,只需停掉后端
        }
    }

    @Override
    public String toString() {
        String state = disposed ? "disposed" : expanded ? "expanded" : "collapsed";
        FunctionPanel current = panel;
        String overlay = current != null && current.isOverlayVisible() ? "visible" : "hidden";
        String importing = importingCase == null ? "" : ", importing=" + importingCase;
        return "FundAnalysisPlugin[" + state + ", overlay=" + overlay + importing + ", backend=" + getBaseUrl()
                + ", home=" + options.home() + "]";
    }

    // ---------- 内部状态机(均在 UI 线程) ----------

    private void toggleInternal() {
        if (isExpanded()) {
            collapseInternal();
        } else {
            expandInternal(false);
        }
    }

    /** 用户点了悬浮球:展开时把键盘焦点交给页面(宿主窗口本来就是前台) */
    private void toggleFromBall() {
        if (isExpanded()) {
            collapseInternal();
        } else {
            expandInternal(true);
        }
    }

    /** 悬浮球被拖动:展开中的面板贴着它重新排布 */
    private void onBallDragged() {
        refitPanel();
        if (!disposed) {
            ball.toFront();
        }
    }

    /** 宿主客户区大小变化:各窗口已各自就位,展开中的面板贴着悬浮球重新排布 */
    private void refitPanel() {
        FunctionPanel current = panel;
        if (!disposed && expanded && current != null) {
            current.refit();
        }
    }

    private void expandInternal(boolean focusPage) {
        if (disposed || host.isDisposed()) return;
        FunctionPanel current = panel();
        current.show();
        expanded = true;
        ball.toFront();
        focusPageWhenShown = focusPage;
        if (!pageReady()) {
            startPage(LOADING_START);
            return;
        }
        if (reloadReason != null) {
            // 页面还在,但内容已经不是当前的了(换了案件、流水更新了,或后端重启过):重新加载即可
            reloadPage(reloadReason);
            return;
        }
        if (importingCurrentCase()) {
            // 页面显示的就是当前案件,主程序正在往里写流水:先盖着接收进度,写完再刷新
            current.showImportProgress(importProgress);
            return;
        }
        current.hideOverlay();
        focusPage();
    }

    /** 已有页面可以直接用:页面、后端都在,页面控件也还在,并且没有启动流程正在进行 */
    private boolean pageReady() {
        return page != null && !page.isDead() && backend.isRunning() && !starting
                && pageControl != null && !pageControl.isDisposed();
    }

    /**
     * 宿主换了案件:页面正展开着就立即换成新案件,否则留到下次展开时再重新加载。
     * 同一个案件原样再交一次时页面不动(主程序每次切到研判功能都交一遍案件是常见做法)。
     */
    private void applyCase(CaseInfo info) {
        boolean same = Objects.equals(info, caseInfo);
        caseInfo = info;
        if (same && reloadReason == null) return;
        if (disposed || page == null || page.isDead()) return; // 页面创建时会带上新案件
        reloadPage(LOADING_CASE);
    }

    /**
     * 让页面按最新内容重新加载:能加载就立即加载。页面或后端还没就绪、或主程序正往当前案件里写流水时,
     * 先记下原因,等就绪或入库结束再加载(见 onAppReady、startPage、importFinished、expandInternal)。
     */
    private void reloadPage(String reason) {
        reloadReason = reason;
        if (!expanded || !pageReady()) return;
        if (importingCurrentCase()) {
            // 免得页面先显示半截数据、入库完又立刻刷新一遍
            panel().showImportProgress(importProgress);
            return;
        }
        panel().showLoading(reason);
        loadPage(backend.baseUrl());
    }

    /** 主程序正往当前案件里写流水(正在入库,或排着队还没开始) */
    private boolean importingCurrentCase() {
        String id = caseInfo == null ? "" : caseInfo.id();
        return !id.isEmpty() && (id.equals(importingCase) || importQueue.contains(id));
    }

    private void collapseInternal() {
        FunctionPanel current = panel;
        if (disposed || !expanded || current == null) return;
        expanded = false;
        current.hide();
        ball.setVisible(ballVisible);
        listeners.forEach(Listener::onCollapsed);
    }

    private FunctionPanel panel() {
        FunctionPanel current = panel;
        if (current == null || current.isDisposed()) {
            // 面板窗口被外部销毁过(正常使用不会发生):连同里面的页面控件一并重建
            current = new FunctionPanel(host, layer.createWindow(SWT.NO_TRIM), ball::getBounds,
                    this::collapseInternal);
            panel = current;
        }
        return current;
    }

    /** 启动(或确认)后端,必要时创建页面,然后加载;耗时部分在后台线程。loadingText 是期间加载遮罩上的文字 */
    private void startPage(String loadingText) {
        if (starting || disposed) return;
        starting = true;
        FunctionPanel current = panel();
        current.showLoading(loadingText);
        onWorker(() -> {
            String url = null;
            WebPage fresh = null;
            Throwable failure = null;
            try {
                url = backend.start();
                if (page == null || page.isDead()) {
                    fresh = options.pageFactory().create(display, options,
                            this::collapseInternal, this::onAppReady, this::onPageDead);
                    fresh.prepare();
                }
            } catch (Throwable error) {
                failure = error;
                if (fresh != null) {
                    disposeQuietly(fresh);
                }
                PluginLog.error("功能页面启动失败", error);
            }
            String readyUrl = url;
            WebPage readyPage = fresh;
            Throwable problem = failure;
            Ui.async(display, () -> {
                starting = false;
                if (disposed) return;
                if (problem != null) {
                    String message = describe(problem);
                    panel().showError(message, () -> startPage(LOADING_START));
                    listeners.forEach(listener -> listener.onError(message));
                    return;
                }
                if (readyPage != null) {
                    page = readyPage;
                }
                if (importingCurrentCase()) {
                    // 主程序正往当前案件里写流水:等入库结束再加载(importFinished 会接着做)
                    reloadReason = LOADING_TRANSACTIONS;
                    panel().showImportProgress(importProgress);
                    return;
                }
                loadPage(readyUrl);
            });
        });
    }

    private void loadPage(String url) {
        awaitingReady = true;
        reloadReason = null;
        FunctionPanel current = panel();
        if (pageControl == null || pageControl.isDisposed()) {
            pageControl = page.createControl(current.contentParent());
            keepEscapeInPage(pageControl);
            current.pageMounted();
        }
        // 宿主提供的案件在页面启动前交给页面,页面一加载就能读到
        page.setCase(CaseJson.of(caseInfo));
        page.load(url + PAGE_PATH);
        focusPage();
        // 页面始终没有报告就绪(例如桥接注入失败)时,兜底撤掉遮罩
        int serial = ++loadSerial;
        display.timerExec(READY_TIMEOUT_MS, () -> readyFallback(serial));
    }

    /**
     * 页面里的 Esc 留给网页自己处理(例如关闭页面里弹出的对话框)。
     * SWT 自带浏览器会把 Esc 交给 SWT 的默认处理——关闭所在的窗口;在这里拦下,与 JxBrowser 的行为一致。
     */
    private static void keepEscapeInPage(Control control) {
        control.addListener(SWT.Traverse, event -> {
            if (event.detail == SWT.TRAVERSE_ESCAPE) {
                event.doit = false;
            }
        });
    }

    /** 面板由用户点击悬浮球打开时,键盘焦点进入页面 */
    private void focusPage() {
        if (!focusPageWhenShown) return;
        focusPageWhenShown = false;
        if (pageControl != null && !pageControl.isDisposed()) {
            pageControl.setFocus();
        }
    }

    /** 页面长时间没报告就绪:撤下遮罩。期间又重新加载过的话,这一次的兜底作废 */
    private void readyFallback(int serial) {
        if (serial == loadSerial && awaitingReady && !starting) {
            PluginLog.warn("页面未在 %d 秒内报告就绪,撤下加载遮罩", READY_TIMEOUT_MS / 1000);
            onAppReady();
        }
    }

    private void onAppReady() {
        if (disposed || !awaitingReady) return;
        awaitingReady = false;
        FunctionPanel current = panel;
        if (current != null) {
            current.hideOverlay();
        }
        if (reloadReason != null) {
            // 加载期间案件或流水又变了:页面上的内容不是最新的,再加载一次
            reloadPage(reloadReason);
            return;
        }
        if (isExpanded()) {
            listeners.forEach(Listener::onExpanded);
        }
    }

    /** 页面崩溃或被关闭:丢弃并提示重建 */
    private void onPageDead() {
        Ui.async(display, () -> {
            if (disposed) return;
            dropPage();
            panel().showError("浏览器页面已停止。", () -> startPage(LOADING_START));
        });
    }

    /** 后端意外退出:自动重启并重新加载;反复秒退则停止重试,等用户手动重试 */
    private void onBackendExited(int exitCode, long uptimeMillis) {
        reloadReason = LOADING_RECOVER;
        quickRestarts = uptimeMillis < QUICK_EXIT_MILLIS ? quickRestarts + 1 : 0;
        PluginLog.warn("后端意外退出(退出码 %d,运行 %d 秒)", exitCode, uptimeMillis / 1000);
        Ui.async(display, () -> {
            if (disposed || !isExpanded()) return;
            if (quickRestarts < MAX_QUICK_RESTARTS) {
                startPage(LOADING_RECOVER);
            } else {
                panel().showError("研判服务反复异常退出,已停止自动重启。", () -> startPage(LOADING_START));
            }
        });
    }

    private void dropPage() {
        if (pageControl != null && !pageControl.isDisposed()) {
            pageControl.dispose();
        }
        pageControl = null;
        WebPage old = page;
        page = null;
        if (old != null) {
            onWorker(() -> disposeQuietly(old));
        }
    }

    private void disposeInternal() {
        if (disposed) return;
        disposed = true;
        expanded = false;
        try {
            Runtime.getRuntime().removeShutdownHook(shutdownHook);
        } catch (IllegalStateException ignored) {
            // JVM 正在退出,钩子照常执行
        }
        if (!host.isDisposed()) {
            host.removeListener(SWT.Dispose, hostDisposeListener);
        }
        // 还没完成的流水入库到此为止:等着的 Future 不能一直悬着
        importer.shutdownNow();
        for (CompletableFuture<?> pending : pendingImports) {
            pending.completeExceptionally(new IllegalStateException("插件已释放"));
        }
        HostDataClient client = hostData;
        if (client != null) {
            client.close();
        }
        // 先释放窗口(连带 BrowserView),再在后台关闭浏览器与后端
        if (ball != null) {
            ball.dispose();
        }
        FunctionPanel currentPanel = panel;
        if (currentPanel != null) {
            currentPanel.dispose();
        }
        if (layer != null) {
            layer.dispose();
        }
        WebPage currentPage = page;
        page = null;
        onWorker(() -> {
            if (currentPage != null) {
                disposeQuietly(currentPage);
            }
            backend.stop();
            PluginLog.info("插件已释放");
            PluginLog.close();
        });
        worker.shutdown();
    }

    // ---------- 主程序提供的流水和人员 ----------

    private CompletableFuture<Long> importTransactions(String caseId, boolean replace,
            Iterable<TransactionInfo> transactions) {
        String id = requireCaseId(caseId);
        Objects.requireNonNull(transactions, "transactions");
        return enqueue(id, (baseUrl, target, result) ->
                pushTransactions(baseUrl, target, replace, transactions, result));
    }

    private CompletableFuture<Long> importPersons(String caseId, boolean replace, Iterable<PersonInfo> persons) {
        String id = requireCaseId(caseId);
        Objects.requireNonNull(persons, "persons");
        return enqueue(id, (baseUrl, target, result) -> pushPersons(baseUrl, target, replace, persons, result));
    }

    private static String requireCaseId(String caseId) {
        Objects.requireNonNull(caseId, "案件标识");
        String id = caseId.trim();
        if (id.isEmpty()) {
            throw new IllegalArgumentException("案件标识不能为空");
        }
        return id;
    }

    /**
     * 一次入库任务:把结果交给 result,返回案件的数据有了哪方面的变化(给页面重新加载用),没变化返回 null;
     * 可从任意线程调用
     */
    @FunctionalInterface
    private interface ImportTask<T> {
        String run(String baseUrl, String caseId, CompletableFuture<T> result) throws Exception;
    }

    private <T> CompletableFuture<T> enqueue(String caseId, ImportTask<T> task) {
        CompletableFuture<T> result = new CompletableFuture<>();
        if (disposed) {
            result.completeExceptionally(new IllegalStateException("插件已释放"));
            return result;
        }
        // 先登记再排队:登记之后页面就知道"这个案件的数据还在路上",加载页面前会等它
        importQueue.add(caseId);
        pendingImports.add(result);
        try {
            importer.execute(() -> runImport(caseId, task, result));
        } catch (RejectedExecutionException e) {
            importQueue.remove(caseId);
            pendingImports.remove(result);
            result.completeExceptionally(new IllegalStateException("插件已释放", e));
        }
        return result;
    }

    /** 入库线程:依次执行排到的任务;结束时通知界面线程 */
    private <T> void runImport(String caseId, ImportTask<T> task, CompletableFuture<T> result) {
        importingCase = caseId;
        importQueue.remove(caseId);
        String change = null;
        try {
            change = task.run(backend.start(), caseId, result);
        } catch (Throwable error) {
            result.completeExceptionally(importFailure(error, DATA, 0));
        } finally {
            if (!result.isDone()) {
                result.completeExceptionally(importFailure(new IllegalStateException("入库没有结果"), DATA, 0));
            }
            pendingImports.remove(result);
            importingCase = null;
            String touched = change;
            Ui.async(display, () -> importFinished(caseId, touched));
        }
    }

    /** 入库结束(UI 线程):撤掉进度;案件的数据有变化时让页面显示最新的 */
    private void importFinished(String caseId, String change) {
        if (disposed) return;
        FunctionPanel current = panel;
        if (current != null) {
            current.hideImportProgress();
        }
        if (caseInfo == null || !caseInfo.id().equals(caseId)) return; // 入库的不是当前案件,页面不用动
        if (change != null && reloadReason == null) {
            reloadReason = change;
        }
        if (reloadReason != null) {
            // 还排着同案件的入库任务时会再等一等,由最后一个任务结束时分隔刷新
            reloadPage(reloadReason);
        }
    }

    /**
     * 把一批批流水送进后端。按本方户名攒批:同一户名的流水归到同一个来源,
     * 主程序边取边给时各户名的流水可能交错出现,所以每个户名各攒各的,攒够一批就发。
     */
    private String pushTransactions(String baseUrl, String caseId, boolean replace,
            Iterable<TransactionInfo> transactions, CompletableFuture<Long> result) {
        Map<String, List<TransactionInfo>> buffers = new LinkedHashMap<>();
        int buffered = 0;
        long accepted = 0;
        long total = -1;
        boolean replaced = false;
        try {
            HostDataClient client = hostData();
            for (TransactionInfo row : transactions) {
                Objects.requireNonNull(row, "流水记录不能为 null");
                List<TransactionInfo> buffer = buffers.computeIfAbsent(row.ownName(), owner -> new ArrayList<>());
                buffer.add(row);
                buffered++;
                if (buffer.size() >= IMPORT_BATCH_ROWS || buffered >= IMPORT_BUFFER_LIMIT) {
                    Map.Entry<String, List<TransactionInfo>> full = largest(buffers);
                    total = send(client, baseUrl, caseId, full.getKey(), full.getValue(),
                            replace && !replaced, false);
                    replaced |= replace;
                    accepted += full.getValue().size();
                    buffers.remove(full.getKey());
                    buffered -= full.getValue().size();
                    reportProgress(caseId, TRANSACTIONS, total, false);
                }
            }
            // 收尾:各户名剩下的发完;最后再发一个(通常没有流水的)收尾批并标上 last,
            // 后端据此知道这次交付结束了,好预热统计;主程序一笔流水都没交时它就是唯一的一批
            for (Map.Entry<String, List<TransactionInfo>> entry : buffers.entrySet()) {
                total = send(client, baseUrl, caseId, entry.getKey(), entry.getValue(), replace && !replaced, false);
                replaced |= replace;
                accepted += entry.getValue().size();
                reportProgress(caseId, TRANSACTIONS, total, false);
            }
            total = send(client, baseUrl, caseId, "", List.of(), replace && !replaced, true);
            replaced |= replace;
            reportProgress(caseId, TRANSACTIONS, total, true);
            PluginLog.info("主程序提供的流水已入库: 案件 %s 本次 %d 笔, 现共 %d 笔", caseId, accepted, total);
            result.complete(total);
            return accepted > 0 || replaced ? LOADING_TRANSACTIONS : null;
        } catch (Throwable error) {
            PluginLog.warn("主程序提供的流水入库失败: 案件 %s 已入库 %d 笔 - %s", caseId, accepted, error);
            result.completeExceptionally(importFailure(error, TRANSACTIONS, accepted));
            return accepted > 0 || replaced ? LOADING_TRANSACTIONS : null;
        }
    }

    /**
     * 把主程序交来的人员分批送进后端,每批 {@link #IMPORT_BATCH_ROWS} 条;全量替换时第一批带替换标记。
     * 最后总要把手里剩的(哪怕一条都没有)发出去:一条人员都没交的全量替换就等于清空。
     */
    private String pushPersons(String baseUrl, String caseId, boolean replace,
            Iterable<PersonInfo> persons, CompletableFuture<Long> result) {
        List<PersonInfo> buffer = new ArrayList<>();
        long accepted = 0;
        long total = -1;
        boolean replaced = false;
        try {
            HostDataClient client = hostData();
            for (PersonInfo row : persons) {
                Objects.requireNonNull(row, "人员记录不能为 null");
                buffer.add(row);
                if (buffer.size() >= IMPORT_BATCH_ROWS) {
                    total = sendPersons(client, baseUrl, caseId, buffer, replace && !replaced);
                    replaced |= replace;
                    accepted += buffer.size();
                    buffer.clear();
                    reportProgress(caseId, PERSONS, total, false);
                }
            }
            total = sendPersons(client, baseUrl, caseId, buffer, replace && !replaced);
            reportProgress(caseId, PERSONS, total, true);
            PluginLog.info("主程序提供的人员信息已入库: 案件 %s 本次 %d 条, 现共 %d 人", caseId, accepted, total);
            result.complete(total);
            return accepted > 0 || replace ? LOADING_PERSONS : null;
        } catch (Throwable error) {
            PluginLog.warn("主程序提供的人员信息入库失败: 案件 %s 已入库 %d 条 - %s", caseId, accepted, error);
            result.completeExceptionally(importFailure(error, PERSONS, accepted));
            return accepted > 0 || replaced ? LOADING_PERSONS : null;
        }
    }

    /** 清空主程序提供给某个案件的流水(入库线程) */
    private String clearOnImporter(String baseUrl, String caseId, CompletableFuture<Void> result) {
        try {
            hostData().clear(baseUrl, TransactionJson.caseRef(caseInfo, caseId));
            PluginLog.info("主程序提供的流水已清空: 案件 %s", caseId);
            result.complete(null);
            return LOADING_TRANSACTIONS;
        } catch (Throwable error) {
            PluginLog.warn("清空主程序提供的流水失败: 案件 %s - %s", caseId, error);
            result.completeExceptionally(importFailure(error, TRANSACTIONS, 0));
            return null;
        }
    }

    /** 清空主程序提供给某个案件的人员(入库线程) */
    private String clearPersonsOnImporter(String baseUrl, String caseId, CompletableFuture<Void> result) {
        try {
            hostData().clearPersons(baseUrl, TransactionJson.caseRef(caseInfo, caseId));
            PluginLog.info("主程序提供的人员信息已清空: 案件 %s", caseId);
            result.complete(null);
            return LOADING_PERSONS;
        } catch (Throwable error) {
            PluginLog.warn("清空主程序提供的人员信息失败: 案件 %s - %s", caseId, error);
            result.completeExceptionally(importFailure(error, PERSONS, 0));
            return null;
        }
    }

    private long send(HostDataClient client, String baseUrl, String caseId, String owner,
            List<FundAnalysisPlugin.TransactionInfo> rows, boolean replace, boolean last)
            throws Exception {
        String body = TransactionJson.batch(TransactionJson.caseRef(caseInfo, caseId), owner, replace, last, rows);
        return client.send(baseUrl, body).total();
    }

    private long sendPersons(HostDataClient client, String baseUrl, String caseId,
            List<FundAnalysisPlugin.PersonInfo> rows, boolean replace) throws Exception {
        String body = PersonJson.batch(TransactionJson.caseRef(caseInfo, caseId), replace, rows);
        return client.sendPersons(baseUrl, body).total();
    }

    private static Map.Entry<String, List<TransactionInfo>> largest(Map<String, List<TransactionInfo>> buffers) {
        Map.Entry<String, List<TransactionInfo>> largest = null;
        for (Map.Entry<String, List<TransactionInfo>> entry : buffers.entrySet()) {
            if (largest == null || entry.getValue().size() > largest.getValue().size()) {
                largest = entry;
            }
        }
        return largest;
    }

    /** 传送通道:第一次交流水时才建立(只在入库线程上调用) */
    private HostDataClient hostData() {
        HostDataClient client = hostData;
        if (client == null) {
            client = new HostDataClient();
            hostData = client;
            if (disposed) {
                client.close();
                throw new IllegalStateException("插件已释放");
            }
        }
        return client;
    }

    /**
     * 把入库进度记下来,并写到页面的加载遮罩上(页面正展开着、入库的就是当前案件时);至多每 150ms 写一次。
     * total 小于 0 表示还不知道现在共多少(例如出错了)。
     */
    private void reportProgress(String caseId, DataKind kind, long total, boolean force) {
        String text = "正在接收主程序提供的" + kind.label() + "…"
                + (total < 0 ? "" : " 已接收 " + total + " " + kind.unit());
        importProgress = text;
        long now = System.nanoTime();
        if (!force && now - lastProgressNanos < PROGRESS_INTERVAL_NANOS) return;
        lastProgressNanos = now;
        Ui.async(display, () -> {
            FunctionPanel current = panel;
            if (!disposed && expanded && current != null && caseInfo != null && caseInfo.id().equals(caseId)) {
                current.showImportProgress(text);
            }
        });
    }

    /** 把入库中的异常转成给主程序看的一句话 */
    private static Exception importFailure(Throwable error, DataKind kind, long accepted) {
        String label = kind.label();
        String detail;
        if (error instanceof HostDataClient.Rejected || error instanceof BackendService.BackendException) {
            detail = error.getMessage();
        } else if (error instanceof InterruptedException) {
            detail = "插件已释放," + label + "没有完整入库";
        } else if (error instanceof IOException) {
            detail = "无法把" + label + "交给研判服务: " + error;
        } else {
            detail = error.toString();
        }
        String message = accepted > 0
                ? label + "入库失败(前 " + accepted + " " + kind.unit() + "已入库): " + detail
                : label + "入库失败: " + detail;
        return new ImportException(message, accepted, error);
    }

    // ---------- 工具 ----------

    /** 投递到 UI 线程;插件已释放或 Display 已关闭时忽略 */
    private void onUi(Runnable action) {
        if (disposed || display.isDisposed()) return;
        Runnable guarded = () -> {
            if (!disposed) {
                action.run();
            }
        };
        if (Ui.isUiThread(display)) {
            guarded.run();
        } else {
            display.asyncExec(guarded);
        }
    }

    private void onWorker(Runnable action) {
        try {
            worker.execute(action);
        } catch (RejectedExecutionException ignored) {
            // 插件已释放
        }
    }

    private void stopBackendQuietly() {
        try {
            backend.stop();
        } catch (RuntimeException e) {
            PluginLog.warn("停止后端失败: %s", e.toString());
        }
    }

    private static void disposeQuietly(WebPage target) {
        try {
            target.dispose();
        } catch (RuntimeException e) {
            PluginLog.warn("释放页面失败: %s", e.toString());
        }
    }

    /** 把异常转成给用户看的一句话 */
    private static String describe(Throwable error) {
        for (Throwable cause = error; cause != null; cause = cause.getCause()) {
            if (cause instanceof BackendService.BackendException) {
                return cause.getMessage();
            }
            if (cause instanceof NoLicenseException) {
                return "没有可用的 JxBrowser 许可,功能页面无法显示。\n"
                        + "挂载插件时请传入宿主已授权的引擎(PluginOptions.builder().engine(...)),"
                        + "或提供许可密钥(licenseKey / 环境变量 FUND_JXBROWSER_LICENSE)。";
            }
            if (cause instanceof LicenseException) {
                return "浏览器引擎许可无效:" + cause.getMessage();
            }
        }
        String message = error.getMessage();
        return "功能页面启动失败:" + error.getClass().getSimpleName() + (message == null ? "" : " - " + message);
    }
}
