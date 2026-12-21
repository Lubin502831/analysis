package com.fundanalysis.plugin.demo;

import com.fundanalysis.plugin.FundAnalysisPlugin;
import com.fundanalysis.plugin.PluginOptions;
import org.eclipse.swt.SWT;
import org.eclipse.swt.graphics.GC;
import org.eclipse.swt.graphics.ImageData;
import org.eclipse.swt.graphics.Rectangle;
import org.eclipse.swt.internal.win32.OS;
import org.eclipse.swt.layout.GridData;
import org.eclipse.swt.layout.GridLayout;
import org.eclipse.swt.widgets.Button;
import org.eclipse.swt.widgets.Canvas;
import org.eclipse.swt.widgets.Combo;
import org.eclipse.swt.widgets.Composite;
import org.eclipse.swt.widgets.Display;
import org.eclipse.swt.widgets.FileDialog;
import org.eclipse.swt.widgets.Label;
import org.eclipse.swt.widgets.Menu;
import org.eclipse.swt.widgets.MessageBox;
import org.eclipse.swt.widgets.Monitor;
import org.eclipse.swt.widgets.Shell;
import org.eclipse.swt.widgets.Text;

import javax.imageio.ImageIO;
import java.awt.AWTException;
import java.awt.Color;
import java.awt.Graphics2D;
import java.awt.GraphicsEnvironment;
import java.awt.Image;
import java.awt.MouseInfo;
import java.awt.Point;
import java.awt.Polygon;
import java.awt.RenderingHints;
import java.awt.Robot;
import java.awt.Shape;
import java.awt.event.InputEvent;
import java.awt.event.KeyEvent;
import java.awt.event.MouseEvent;
import java.awt.Toolkit;
import java.awt.image.BufferedImage;
import java.awt.image.MultiResolutionImage;
import java.io.IOException;
import java.lang.reflect.Field;
import java.math.BigDecimal;
import java.net.HttpURLConnection;
import java.net.URI;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.LocalDateTime;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.Comparator;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.ExecutionException;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.TimeoutException;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.function.BooleanSupplier;

/**
 * 独立演示宿主:一个普通的 SWT 窗口,把插件挂上去。
 *
 * <pre>
 * FundAnalysisDemo [--home 数据目录] [--engine jxbrowser|swt] [--auto | --check | --drag] [--floating] [--shots 截图目录]
 * </pre>
 *
 * <ul>
 *   <li>{@code --engine}:页面实现。默认 jxbrowser(真实插件,需要许可或宿主共享的引擎);
 *       swt 用 SWT 自带的 WebView2 替代,没有 JxBrowser 许可时也能体验完整流程</li>
 *   <li>{@code --check}:自动验证一遍并把每一步的结果打印到标准输出。只通过插件接口操作,不动鼠标键盘</li>
 *   <li>{@code --auto}:在 {@code --check} 的基础上再用真实的鼠标键盘事件操作悬浮球和页面
 *       (拖动、右键菜单、单击展开、点击页面里的按钮、输入文字并按 Esc、弹出文件对话框),
 *       期间会接管鼠标键盘约两分钟,请勿操作;最后一步在焦点位于页面时按 Alt+F4:
 *       嵌入模式下关闭的是本窗口,验证宿主关闭时插件和后端随之退出,独立窗口模式下只收起面板</li>
 *   <li>{@code --floating}:不嵌入宿主窗口,改用贴着宿主移动的无边框独立窗口(插件配置 embedInHost(false))</li>
 *   <li>{@code --drag}:只量悬浮球的拖动流畅度(页面收起、展开各一次)和页面的绘制帧率,约 20 秒后退出;
 *       不占用鼠标键盘,量的时候演示窗口会暂时盖在最上面。配合 {@code --floating} 量独立窗口模式,
 *       配合 {@code --heavy-host} 量宿主内容重绘很慢的情况(这正是悬浮圆会拖得滞后的场景),
 *       加 {@code --plain-ball} 是对照:悬浮圆用普通子窗口</li>
 *   <li>{@code --heavy-host}:宿主的内容区换成每重绘一次要 20 毫秒的画布,模拟主程序里的重型内容</li>
 *   <li>{@code --shots}:自动验证各步骤的截图(只截取本程序窗口覆盖的区域)到指定目录</li>
 * </ul>
 *
 * <p>窗口底部的「主程序的案件」下拉框和两个按钮模拟主程序打开案件:把案件交给插件({@code setCase} / {@code openCase}),
 * 同时把这个案件的流水交给插件({@code setTransactions},样例数据见 {@link SampleTransactions})。
 * 启动时已经交出了第一个案件和它的流水,所以单击悬浮球直接进入该案件。
 * 插件本身不提供案件管理,页面上也不上传文件:案件和流水都来自主程序,
 * 主程序没有交案件时页面会提示先在主程序里打开案件。
 */
public final class FundAnalysisDemo {

    private static final String DIALOG_CLASS = "#32770";

    /** 启动时主程序交给插件的第一个案件的流水:入库完成后得到案件里的流水总笔数 */
    private static volatile CompletableFuture<Long> startupData;
    /** 启动时主程序交给插件的第一个案件的人员:入库完成后得到案件里的人员总数 */
    private static volatile CompletableFuture<Long> startupPersons;

    private FundAnalysisDemo() {}

    public static void main(String[] args) {
        Settings settings = Settings.parse(args);
        Display display = new Display();
        HostWindow host = new HostWindow(display, settings);
        FundAnalysisPlugin plugin = attach(host, settings);
        host.shell.open();
        Monitor monitor = display.getPrimaryMonitor();
        step("已启动 " + plugin);
        step("显示环境: 缩放=" + monitor.getZoom() + "% 工作区=" + monitor.getClientArea());
        Thread auto = null;
        if (settings.auto || settings.check || settings.drag) {
            Runnable sequence = settings.drag
                    ? () -> runDragTest(display, host.shell, plugin, settings)
                    : () -> runAutomatically(display, host.shell, plugin, settings);
            auto = new Thread(null, sequence, "demo-auto");
            auto.setDaemon(true);
            auto.start();
            // 自动流程占着鼠标键盘。万一卡死(例如界面线程停在对话框里等),8 分钟后打印线程状态并直接退出
            Thread flow = auto;
            Thread watchdog = new Thread(() -> {
                try {
                    flow.join(TimeUnit.MINUTES.toMillis(8));
                } catch (InterruptedException e) {
                    return;
                }
                if (flow.isAlive()) {
                    step("ABORTED 自动流程 8 分钟没有结束,线程状态:\n    main: " + stackOf("main")
                            + "\n    demo-auto: " + stackOf("demo-auto"));
                    releaseInjectedKeys(autoRobot);
                    Runtime.getRuntime().halt(3);
                }
            }, "demo-watchdog");
            watchdog.setDaemon(true);
            watchdog.start();
        }
        while (!host.shell.isDisposed()) {
            if (!display.readAndDispatch()) {
                display.sleep();
            }
        }
        plugin.dispose();
        display.dispose();
        step("已退出");
        if (auto != null && auto.isAlive()) {
            try {
                auto.join(TimeUnit.SECONDS.toMillis(20)); // 自动验证可能以"关闭宿主窗口"收尾,等它报告结果
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
            }
        }
    }

    /** 演示宿主内容区的说明 */
    private static final String HELP = "这是一个普通的 SWT 主窗口,用来模拟主程序(宿主)。\n\n"
            + "右下角的悬浮圆就是插件在主程序里的全部占位:\n"
            + "  · 单击悬浮圆 → 功能页面在主程序窗口内部、贴着悬浮球展开(不是另开一个窗口)\n"
            + "  · 插件只负责 AI 研判:案件、流水和人员这些数据都由主程序交给插件"
            + "(setCase / setTransactions / setPersons),\n"
            + "    页面直接就是这个案件的研判工作台,不需要在页面里建案件、传文件、录人员\n"
            + "  · 拖动可移动悬浮球,展开的页面会跟着它;右键有菜单\n"
            + "  · 展开后悬浮球仍在:再点一次,或点页面里的「收起」→ 收回悬浮球,页面状态保留\n"
            + "  · 后端(Go)在主程序第一次交流水时启动,插件释放时随之退出\n\n"
            + "下面演示主程序如何调用插件 API:在「主程序的案件」里选一个案件,点「交给插件」或"
            + "「交给插件并展开」,插件会收到这个案件、它的样例流水和样例人员;选「未打开案件」等于收回案件。";

    /** 模拟宿主:一个带内容区和工具条的主窗口 */
    private static final class HostWindow {

        final Shell shell;
        final Label status;
        final Combo caseBox;
        final Button handOver;
        final Button openCase;
        final Button toggle;
        final Button fromThread;
        final Button state;
        final Button quit;

        HostWindow(Display display, Settings settings) {
            shell = new Shell(display, SWT.SHELL_TRIM);
            shell.setText("演示宿主 · SWT 桌面程序" + (settings.heavyHost ? "(重绘很慢的内容区)" : ""));
            Monitor monitor = display.getPrimaryMonitor();
            Rectangle work = monitor.getClientArea();
            double scale = Math.max(1.0, monitor.getZoom() / 100.0); // SWT 用物理像素,缩放比例取自显示器
            shell.setSize(Math.min((int) (1320 * scale), work.width - (int) (80 * scale)),
                    Math.min((int) (920 * scale), work.height - (int) (80 * scale)));
            // 居中于工作区,避免压到任务栏
            shell.setLocation(work.x + (work.width - shell.getSize().x) / 2,
                    work.y + (work.height - shell.getSize().y) / 2);

            Composite body = new Composite(shell, SWT.NONE);
            shell.setLayout(new GridLayout(1, false));
            body.setLayoutData(new GridData(SWT.FILL, SWT.FILL, true, true));
            body.setLayout(new GridLayout(1, false));

            if (settings.heavyHost) {
                // 重绘很慢的内容区:模拟主程序里的大画布(每重绘一次要 20 毫秒),用来量悬浮球拖动受不受它拖累
                Canvas content = new Canvas(body, SWT.BORDER);
                content.setLayoutData(new GridData(SWT.FILL, SWT.FILL, true, true));
                content.addListener(SWT.Paint, event -> {
                    GC gc = event.gc;
                    gc.setBackground(display.getSystemColor(SWT.COLOR_LIST_BACKGROUND));
                    gc.fillRectangle(content.getClientArea());
                    gc.setForeground(display.getSystemColor(SWT.COLOR_LIST_FOREGROUND));
                    int y = 10;
                    for (String line : HELP.split("\n")) {
                        gc.drawText(line, 10, y, true);
                        y += gc.getFontMetrics().getHeight();
                    }
                    try {
                        Thread.sleep(20);
                    } catch (InterruptedException e) {
                        Thread.currentThread().interrupt();
                    }
                });
            } else {
                Text content = new Text(body, SWT.MULTI | SWT.WRAP | SWT.BORDER | SWT.V_SCROLL | SWT.READ_ONLY);
                content.setLayoutData(new GridData(SWT.FILL, SWT.FILL, true, true));
                content.setText(HELP);
            }

            Composite caseBar = new Composite(body, SWT.NONE);
            caseBar.setLayoutData(new GridData(SWT.FILL, SWT.TOP, true, false));
            caseBar.setLayout(new GridLayout(4, false));
            new Label(caseBar, SWT.NONE).setText("主程序的案件:");
            caseBox = new Combo(caseBar, SWT.READ_ONLY);
            for (String title : CASE_TITLES) {
                caseBox.add(title);
            }
            caseBox.select(1); // 与 attach 时交给插件的默认案件保持一致
            GridData boxData = new GridData(SWT.LEFT, SWT.CENTER, false, false);
            boxData.widthHint = (int) (330 * scale);
            caseBox.setLayoutData(boxData);
            handOver = new Button(caseBar, SWT.PUSH);
            handOver.setText("交给插件 (setCase)");
            openCase = new Button(caseBar, SWT.PUSH);
            openCase.setText("交给插件并展开 (openCase)");

            Composite bar = new Composite(body, SWT.NONE);
            bar.setLayoutData(new GridData(SWT.FILL, SWT.TOP, true, false));
            bar.setLayout(new GridLayout(4, false));
            toggle = new Button(bar, SWT.PUSH);
            toggle.setText("展开 / 收起");
            fromThread = new Button(bar, SWT.PUSH);
            fromThread.setText("后台线程展开");
            state = new Button(bar, SWT.PUSH);
            state.setText("打印状态");
            quit = new Button(bar, SWT.PUSH);
            quit.setText("退出插件");
            status = new Label(body, SWT.NONE);
            status.setLayoutData(new GridData(SWT.FILL, SWT.TOP, true, false));
            status.setText("就绪");
        }
    }

    private static FundAnalysisPlugin attach(HostWindow host, Settings settings) {
        PluginOptions.Builder options = PluginOptions.builder();
        if (settings.home != null) {
            options.home(settings.home);
        }
        if (settings.engine == Engine.SWT) {
            options.pageFactory(SwtBrowserPage::new);
        }
        if (settings.floating) {
            options.embedInHost(false);
        }
        if (settings.plainBall) {
            options.layeredBall(false); // 对照:悬浮圆用普通子窗口(拖动时要宿主为自己重绘)
        }
        FundAnalysisPlugin plugin = FundAnalysisPlugin.attach(host.shell, options.build());
        // 模拟主程序:挂载插件时主程序里已经打开着一个案件,把案件和它的人员、流水一起交给插件。
        // 之后用户单击悬浮圆,直接进入的就是这个案件(数据已经在库里了)
        Handover over = handOver(plugin, host, HOST_CASES[0]);
        startupPersons = over.persons();
        startupData = over.transactions();

        plugin.addListener(new FundAnalysisPlugin.Listener() {
            @Override
            public void onExpanded() {
                host.status.setText("事件:功能页面已展开并就绪 · 后端 " + plugin.getBaseUrl());
            }

            @Override
            public void onCollapsed() {
                host.status.setText("事件:已收起为悬浮球");
            }

            @Override
            public void onError(String message) {
                host.status.setText("事件:出错 - " + message);
            }
        });
        host.toggle.addListener(SWT.Selection, event -> plugin.toggle());
        host.fromThread.addListener(SWT.Selection, event ->
                new Thread(plugin::expand, "demo-background").start());
        // 主程序打开案件:选「未打开案件」等于收回案件(传 null)
        host.handOver.addListener(SWT.Selection, event -> handOver(plugin, host, selectedCase(host)));
        host.openCase.addListener(SWT.Selection, event -> {
            FundAnalysisPlugin.CaseInfo info = selectedCase(host);
            handOver(plugin, host, info);
            plugin.openCase(info);
        });
        host.state.addListener(SWT.Selection, event -> {
            step(String.valueOf(plugin));
            host.status.setText("状态:" + plugin);
        });
        host.quit.addListener(SWT.Selection, event -> plugin.dispose());
        return plugin;
    }

    /** 一次交接里两类数据的入库结果:完成后分别得到案件里的人员总数、流水总笔数 */
    private record Handover(CompletableFuture<Long> persons, CompletableFuture<Long> transactions) {}

    /**
     * 主程序把案件交给插件,同时交出这个案件的人员和流水:先把数据都交完(插件在后台入库,登记之后页面就知道数据在路上),
     * 再交案件。收回了案件(info 为 null)时只交案件。
     */
    private static Handover handOver(FundAnalysisPlugin plugin, HostWindow host, FundAnalysisPlugin.CaseInfo info) {
        CompletableFuture<Long> persons = info == null ? CompletableFuture.completedFuture(0L)
                : plugin.setPersons(info.id(), SamplePersons.of(info));
        CompletableFuture<Long> data = info == null ? CompletableFuture.completedFuture(0L)
                : plugin.setTransactions(info.id(), SampleTransactions.of(info));
        plugin.setCase(info);
        CompletableFuture.allOf(persons, data).whenComplete((unused, error) -> host.shell.getDisplay().asyncExec(() -> {
            if (host.status.isDisposed()) return;
            if (error != null) {
                host.status.setText("数据入库失败: " + error.getMessage());
            } else {
                host.status.setText("主程序已交出案件「" + (info == null ? "" : info.name()) + "」,人员已入库 " + persons.join()
                        + " 人,流水已入库 " + data.join() + " 笔");
            }
        }));
        return new Handover(persons, data);
    }

    // ---------- 主程序提供的案件 ----------

    /** 演示主程序自己的案件:主程序把它们交给插件,插件只负责研判 */
    private static final FundAnalysisPlugin.CaseInfo[] HOST_CASES = {
        new FundAnalysisPlugin.CaseInfo("AJ-2024-0311", "2024-0311 涉赌资金专案", "A440100031100000001",
                "第三方支付通道,涉及 3 张卡"),
        new FundAnalysisPlugin.CaseInfo("AJ-2024-0517", "2024-0517 网络赌博洗钱案", "A440100051700000002", ""),
        new FundAnalysisPlugin.CaseInfo("AJ-2024-0920", "2024-0920 虚拟货币跑分案", "", "只传了名称和标识"),
    };
    /** 主程序窗口「主程序的案件」下拉框的选项:第一项表示没有打开案件 */
    private static final String[] CASE_TITLES = new String[HOST_CASES.length + 1];

    static {
        CASE_TITLES[0] = "（未打开案件）";
        for (int i = 0; i < HOST_CASES.length; i++) {
            CASE_TITLES[i + 1] = HOST_CASES[i].name();
        }
    }

    /** 主程序窗口下拉框当前选中的案件;选「未打开案件」时为 null */
    private static FundAnalysisPlugin.CaseInfo selectedCase(HostWindow host) {
        int index = host.caseBox.getSelectionIndex();
        return index <= 0 ? null : HOST_CASES[index - 1];
    }

    // ---------- 自动验证 ----------

    private static void runAutomatically(Display display, Shell shell, FundAnalysisPlugin plugin, Settings settings) {
        boolean mouse = settings.auto; // --auto 用真实鼠标操作悬浮球和页面;--check 只走插件接口
        CountDownLatch settled = new CountDownLatch(1);
        String[] failure = new String[1];
        plugin.addListener(new FundAnalysisPlugin.Listener() {
            @Override
            public void onExpanded() {
                settled.countDown();
            }

            @Override
            public void onError(String message) {
                failure[0] = message;
                settled.countDown();
            }
        });
        Robot robot = null;
        Point cursor = null;
        boolean[] hostClosed = {false}; // 最后一步由 Alt+F4 关闭宿主窗口,不能再安排窗口销毁
        try {
            sleep(1500);
            snapshot(display, shell, settings, "1-ball");
            Geometry start = geometry(display, shell);
            step("STEP1 悬浮球已显示 嵌入宿主窗口=" + start.ballEmbedded
                    + " 在客户区内=" + inside(start.client, start.ball) + " " + plugin);

            long begin = System.currentTimeMillis();
            if (mouse) {
                robot = new Robot();
                robot.setAutoDelay(40);
                autoRobot = robot;
                cursor = MouseInfo.getPointerInfo().getLocation(); // 结束后把鼠标放回原处
                inputOwner = shell; // 之后每次模拟输入前都确认演示窗口在前台
                display.syncExec(shell::forceActive);

                // 拖动 → 右键菜单 → 左键单击展开
                Rectangle beforeDrag = start.ball;
                Point from = toAwt(beforeDrag.x + beforeDrag.width / 2, beforeDrag.y + beforeDrag.height / 2);
                drag(robot, from, new Point(from.x - DRAG_X, from.y - DRAG_Y));
                sleep(400);
                Rectangle afterDrag = geometry(display, shell).ball;
                step("STEP1b 拖动悬浮球 位移=" + (afterDrag.x - beforeDrag.x) + "," + (afterDrag.y - beforeDrag.y)
                        + "px(期望约 " + (int) Math.round(-DRAG_X * awtScale()) + "," + (int) Math.round(-DRAG_Y * awtScale())
                        + ") 拖动不触发展开=" + !plugin.isExpanded());
            }

            // 页面没展开时:在宿主自己的内容上来回拖,量窗口位置的更新频率和屏幕上的拖影(不用真的鼠标,两种模式都量)
            step("STEP1d 拖动流畅度(页面收起) " + dragProfile(display, shell, screenRobot(), false));

            if (mouse) {
                Rectangle afterDrag = geometry(display, shell).ball;
                Point center = toAwt(afterDrag.x + afterDrag.width / 2, afterDrag.y + afterDrag.height / 2);
                // 右键菜单 → 左键单击展开
                click(robot, center, RIGHT);
                sleep(600);
                boolean menuShown = ballMenuVisible(display, shell);
                snapshot(display, shell, settings, "1c-menu");
                press(robot, KeyEvent.VK_ESCAPE);
                sleep(300);
                step("STEP1c 右键菜单已弹出=" + menuShown + " 按 Esc 后仍显示=" + ballMenuVisible(display, shell));

                // 菜单已关闭;click 会先确认演示窗口在前台,再单击
                click(robot, center, LEFT);
            } else {
                new Thread(plugin::expand, "demo-background").start();
            }
            boolean done = settled.await(25, TimeUnit.SECONDS);
            if (cursor != null) {
                robot.mouseMove(cursor.x, cursor.y);
            }
            long elapsed = System.currentTimeMillis() - begin;
            if (failure[0] != null || !done) {
                step("STEP2 页面启动失败,耗时 " + elapsed + "ms: "
                        + (failure[0] != null ? failure[0] : "等待页面就绪超时") + " " + plugin);
                if (mouse && !plugin.isExpanded()) {
                    // 区分"点击没到达悬浮球"和"点击到了但没展开":再点一次看结果
                    Rectangle ball = geometry(display, shell).ball;
                    click(robot, toAwt(ball.x + ball.width / 2, ball.y + ball.height / 2), LEFT);
                    step("STEP2 再点一次悬浮球后展开=" + waitFor(plugin::isExpanded, 3000) + " " + plugin);
                }
                sleep(1000);
                snapshot(display, shell, settings, "2-error");
                plugin.dispose();
                step("DONE");
                return;
            }
            step("STEP2 " + (mouse ? "左键单击后" : "调用 expand() 后") + "页面就绪,耗时 " + elapsed + "ms " + plugin);
            sleep(2500);
            snapshot(display, shell, settings, "2-expanded");
            Geometry open = geometry(display, shell);
            step("STEP2a 面板嵌入宿主窗口=" + open.panelEmbedded
                    + " 完全在宿主客户区内=" + inside(open.client, open.panel)
                    + " 与悬浮球不重叠=" + !(open.panel != null && open.panel.intersects(open.ball))
                    + " 悬浮球仍显示=" + (open.ball != null)
                    + " 悬浮球在面板之上=" + open.ballAbovePanel
                    + " 布局(物理像素,相对宿主客户区)=" + layout(open)
                    + " 宿主里的垫片窗口=" + orphanChildWindows(display, shell) + "(嵌入时为 2,独立窗口模式为 0)");

            step("STEP2b " + hostMoveResize(display, shell, settings));
            step("STEP2c " + minimizeRestore(display, shell, settings, plugin));
            step("STEP2d " + keepAbove(display, shell, settings));

            // 插件不提供案件管理:点开后直接进入的就是主程序交来的案件,页面里不能有案件列表、新建案件这些入口
            FundAnalysisPlugin.CaseInfo first = HOST_CASES[0];
            FundAnalysisPlugin.CaseInfo second = HOST_CASES[1];
            FundAnalysisPlugin.CaseInfo third = HOST_CASES[2];
            step("STEP2e 点开后直接进入主程序交来的案件=" + pageShows(display, first.name())
                    + " 页面没有案件管理入口=" + noCaseManagement(display)
                    + " getCase().id()=" + plugin.getCase().id());

            // 主程序启动时连同案件一起交出的流水:入库完成后的总笔数应与交出的一致,页面顶部显示的也是这个数
            long handedOver = SampleTransactions.countOf(first);
            String stored = startupData == null ? "启动时没有交流水" : settled(startupData, 60);
            step("STEP2f 主程序交给插件的流水已入库 " + stored + " 笔(交出 " + handedOver + " 笔)"
                    + " 页面顶部的流水笔数=" + txnCountOnPage(display)
                    + " 页面没有上传文件的入口=" + noUploadEntry(display));

            // 主程序连同案件一起交出的人员档案:入库后的人数应与交出的一致,页面「人员档案」里列出的也是这个数
            long personsHanded = SamplePersons.countOf(first);
            String personsStored = startupPersons == null ? "启动时没有交人员" : settled(startupPersons, 60);
            step("STEP2f2 主程序交给插件的人员已入库 " + personsStored + " 人(交出 " + personsHanded + " 人)"
                    + " 页面「人员档案」列出的人数=" + personsOnPage(display));
            // 指定了 --shots 时留一张「人员档案」页的图
            if (openTab(display, "人员档案")) {
                sleep(800);
                snapshot(display, shell, settings, "2f2-persons");
                openTab(display, "案件总览");
            }
            // 页面展开时:把悬浮球拖到页面上面再拖回来,量窗口位置的更新频率和拖影(下面是浏览器视图,最容易卡)
            step("STEP2g 拖动流畅度(页面展开,悬在页面上) " + dragProfile(display, shell, screenRobot(), true));
            // 嵌入的页面自己画得快不快:静止时和连续重绘时各量一次
            step("STEP2h 页面绘制帧率 静止时 " + pageFrameRate(display, false)
                    + " | 连续重绘时 " + pageFrameRate(display, true));

            // 在页面上做标记,稍后再次展开时标记应仍在,证明收起/展开没有重新加载页面
            step("STEP3 页面标记=" + evaluate(display, "window.__faMarker = 'kept'"));
            if (mouse) {
                step("STEP3a " + pageClickCollapse(display, shell, plugin, robot));
            }

            // 主程序切换案件并展开:页面按新案件重新加载,显示的就是这个案件的研判工作台
            step("STEP3b 主程序后台线程调用 openCase(案件 + 流水) 页面就绪="
                    + reload(plugin, () -> new Thread(() -> {
                        plugin.setTransactions(second.id(), SampleTransactions.of(second));
                        plugin.openCase(second);
                    }, "demo-host").start())
                    + " 显示的是交来的案件=" + pageShows(display, second.name())
                    + " 流水笔数=" + txnCountOnPage(display) + "(交出 " + SampleTransactions.countOf(second) + ")"
                    + " 页面已按新案件重新加载=" + "lost".equals(evaluate(display, "window.__faMarker || 'lost'"))
                    + " getCase().id()=" + plugin.getCase().id());

            // 收起状态下换案件:下次展开时显示的就是新案件
            plugin.collapse();
            sleep(600);
            step("STEP3c 收起时 setCase 后 expand 页面就绪=" + reload(plugin, () -> new Thread(() -> {
                plugin.setTransactions(third.id(), SampleTransactions.of(third));
                plugin.setCase(third);
                plugin.expand();
            }, "demo-host").start())
                    + " 显示的是新案件=" + pageShows(display, third.name())
                    + " 流水笔数=" + txnCountOnPage(display) + "(交出 " + SampleTransactions.countOf(third) + ")");

            // 展开状态下换案件:页面立即换成新案件,不需要先收起
            step("STEP3d 展开时 setCase 页面就绪=" + reload(plugin, () -> new Thread(() -> {
                plugin.setTransactions(first.id(), SampleTransactions.of(first));
                plugin.setCase(first);
            }, "demo-host").start())
                    + " 显示的是新案件=" + pageShows(display, first.name())
                    + " 流水笔数=" + txnCountOnPage(display) + "(交出 " + SampleTransactions.countOf(first) + ")"
                    + " 页面没有案件管理入口=" + noCaseManagement(display)
                    + " 仍是展开状态=" + plugin.isExpanded());

            if (mouse) {
                step("STEP3e " + pageTyping(display, shell, settings, plugin, robot, first));
                step("STEP3f 对话框 " + dialogs(display, shell, settings, robot));
            }

            // 主程序追加流水(超过一批的量,分批入库):页面展开着,入库完成后自动刷新成新的笔数
            int beforeAppend = (int) txnCountOnPage(display);
            int appended = 2500;
            String afterAppend = settled(plugin.addTransactions(first.id(), SampleTransactions.extra(first, appended)), 60);
            step("STEP3g 主程序追加 " + appended + " 笔(分批入库) 入库后共 " + afterAppend + " 笔(期望 "
                    + (beforeAppend + appended) + ") 页面自动刷新成新的笔数="
                    + waitFor(() -> txnCountOnPage(display) == (long) beforeAppend + appended, 15000)
                    + " 仍是展开状态=" + plugin.isExpanded());

            // 主程序清空流水:页面提示主程序还没有提供流水
            step("STEP3h 主程序清空流水 完成=" + settled(plugin.clearTransactions(first.id()), 30)
                    + " 页面笔数变为 0=" + waitFor(() -> txnCountOnPage(display) == 0, 15000)
                    + " 页面提示主程序还没有提供流水=" + pageShows(display, "主程序还没有提供这个案件的流水数据"));

            // 主程序重新交全量:页面恢复成原来的笔数
            String restored = settled(plugin.setTransactions(first.id(), SampleTransactions.of(first)), 60);
            step("STEP3i 主程序重新交全量 共 " + restored + " 笔 页面恢复成原来的笔数="
                    + waitFor(() -> txnCountOnPage(display) == beforeAppend, 15000));

            // 流水里混着一笔认不出的收支方向:要明确报错(报出已入库多少笔),不能按字面猜着记成收入或支出
            List<FundAnalysisPlugin.TransactionInfo> tainted = new ArrayList<>(SampleTransactions.extra(first, 2000));
            tainted.add(FundAnalysisPlugin.TransactionInfo.builder(LocalDateTime.of(2024, 3, 11, 9, 30, 0),
                    "借贷不明", BigDecimal.valueOf(100)).build());
            step("STEP3j 流水里有认不出的收支方向 " + rejectedImport(plugin, first.id(), tainted)
                    + " 这一笔没有被记进去(页面笔数 2000)=" + waitFor(() -> txnCountOnPage(display) == 2000, 15000)
                    + " 仍是展开状态=" + plugin.isExpanded());
            // 修正后重新交全量即恢复
            step("STEP3j 修正后重新交全量 共 " + settled(plugin.setTransactions(first.id(), SampleTransactions.of(first)), 60)
                    + " 笔 页面恢复成原来的笔数=" + waitFor(() -> txnCountOnPage(display) == beforeAppend, 15000));

            // 主程序追加人员:页面「人员档案」自动多出来(入库完成后页面重新加载,再切过去数)
            int personsBefore = SamplePersons.countOf(first);
            int personsAdded = 3;
            String personsAfterAppend = settled(plugin.addPersons(first.id(), SamplePersons.extra(first, personsAdded)), 30);
            step("STEP3k 主程序追加 " + personsAdded + " 人 入库后共 " + personsAfterAppend + " 人(期望 "
                    + (personsBefore + personsAdded) + ") 页面「人员档案」自动刷新成新的人数="
                    + waitFor(() -> personsOnPage(display) == (long) personsBefore + personsAdded, 15000));

            // 主程序清空人员:页面提示主程序还没有提供人员
            step("STEP3l 主程序清空人员 完成=" + settled(plugin.clearPersons(first.id()), 30)
                    + " 页面提示主程序还没有提供人员="
                    + personsTabShows(display, "主程序还没有提供这个案件的人员信息"));

            // 主程序重新交全量:页面恢复成原来的人数
            step("STEP3m 主程序重新交人员全量 共 " + settled(plugin.setPersons(first.id(), SamplePersons.of(first)), 30)
                    + " 人 页面恢复成原来的人数=" + waitFor(() -> personsOnPage(display) == personsBefore, 15000));

            // 后端被外部结束后,插件应自动重启后端并恢复页面(地址会变,页面会重新加载)
            CountDownLatch recovered = new CountDownLatch(1);
            plugin.addListener(new FundAnalysisPlugin.Listener() {
                @Override
                public void onExpanded() {
                    recovered.countDown();
                }
            });
            String before = plugin.getBaseUrl();
            boolean killed = killBackend(settings.home);
            long recoverBegin = System.currentTimeMillis();
            boolean back = recovered.await(25, TimeUnit.SECONDS);
            step("STEP4 外部结束后端=" + killed + " 自动恢复=" + back + ",耗时 "
                    + (System.currentTimeMillis() - recoverBegin) + "ms 地址已更新=" + !before.equals(plugin.getBaseUrl())
                    + " " + plugin);
            step("STEP4 恢复后仍是主程序交来的同一案件=" + pageShows(display, first.name()));
            sleep(1500);
            snapshot(display, shell, settings, "4-recovered");

            // 与页面里「收起」按钮走同一条路径:window.fundBridge.collapse()
            step("STEP5 页面内收起 桥接类型=" + evaluate(display, "typeof window.fundBridge")
                    + " 页面有收起按钮=" + evaluate(display, "!!document.querySelector('button[title=\"收起为悬浮球\"]')"));
            runScript(display, "window.fundBridge && window.fundBridge.collapse()");
            sleep(1200);
            step("STEP5 调用后状态 " + plugin);
            snapshot(display, shell, settings, "5-collapsed");

            // 主程序关闭了案件(setCase(null))后再展开:页面提示先在主程序里打开案件
            step("STEP5b 主程序关闭案件后 expand 页面就绪=" + reload(plugin, () -> new Thread(() -> {
                plugin.setCase(null);
                plugin.expand();
            }, "demo-host").start())
                    + " 页面提示先在主程序里打开案件=" + pageShows(display, "请先在主程序中打开案件")
                    + " 页面没有案件管理入口=" + noCaseManagement(display)
                    + " getCase()=" + plugin.getCase());

            // 收起状态下再次交案件:下次展开显示该案件;之后只是展开/收起时不应重新加载
            plugin.collapse();
            sleep(600);
            step("STEP5c 收起时再交案件后 expand 页面就绪=" + reload(plugin, () -> new Thread(() -> {
                plugin.setCase(first);
                plugin.expand();
            }, "demo-host").start())
                    + " 显示的是交来的案件=" + pageShows(display, first.name()));
            step("STEP6a 页面标记=" + evaluate(display, "window.__faMarker = 'kept'"));
            new Thread(plugin::expand, "demo-background").start();
            sleep(1500);
            step("STEP6 后台线程再展开,页面未重载=" + "kept".equals(evaluate(display, "window.__faMarker || 'lost'"))
                    + " " + plugin);
            snapshot(display, shell, settings, "6-reexpanded");

            // 键盘焦点在页面里时按 Alt+F4:嵌入模式下关闭的是宿主窗口,宿主连同插件、后端一起退出
            if (mouse) {
                step("STEP7 " + closeHostWithPageFocused(display, shell, plugin, settings, robot, hostClosed));
                if (hostClosed[0]) {
                    return;
                }
            }

            String baseUrl = plugin.getBaseUrl();
            plugin.collapse();
            sleep(400);
            long stopBegin = System.currentTimeMillis();
            plugin.dispose();
            while (plugin.getBaseUrl() != null
                    && System.currentTimeMillis() - stopBegin < TimeUnit.SECONDS.toMillis(10)) {
                sleep(50);
            }
            sleep(500);
            boolean portClosed = waitPortClosed(baseUrl, 3);
            Boolean processAlive = settings.home == null ? null : backendProcessAlive(settings.home);
            boolean stopped = plugin.getBaseUrl() == null && portClosed && !Boolean.TRUE.equals(processAlive);
            step("STEP8 释放插件耗时 " + (System.currentTimeMillis() - stopBegin) + "ms 后端已停止=" + stopped
                    + " (端口关闭=" + portClosed + " 进程存活=" + processAlive + ")"
                    + " 宿主里残留的窗口=" + orphanChildWindows(display, shell) + " " + plugin);
            step("DONE");
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            step("ABORTED 被中断");
        } catch (AWTException e) {
            step("ABORTED 无法生成鼠标事件: " + e);
        } catch (RuntimeException e) {
            step("ABORTED " + e);
            e.printStackTrace(System.out);
        } finally {
            releaseInjectedKeys(robot); // 不把任何键留在"按着"的状态
            autoRobot = null;
            inputOwner = null;
            if (!hostClosed[0]) {
                display.asyncExec(shell::dispose);
            }
        }
    }

    private static final String PAGE_TITLE = "document.querySelector('.ant-layout-header span')";

    /**
     * 键盘焦点在页面里时按 Alt+F4。嵌入模式下面板不是独立的顶层窗口,系统关闭的是宿主窗口,
     * 宿主连同插件一起退出,后端随之停止;独立窗口模式下 Alt+F4 落在面板自己的窗口上,
     * 面板只收起(关闭请求一律转为收起),宿主不受影响。
     * 宿主关闭后 Display 已销毁,不能再调用 SWT。
     */
    private static String closeHostWithPageFocused(Display display, Shell shell, FundAnalysisPlugin plugin,
            Settings settings, Robot robot, boolean[] hostClosed) throws InterruptedException {
        org.eclipse.swt.graphics.Point[] at = new org.eclipse.swt.graphics.Point[1];
        if (!pagePoint(display, PAGE_TITLE, at)) {
            return "取不到页面标题的位置,跳过";
        }
        click(robot, toAwt(at[0].x, at[0].y), LEFT); // 把键盘焦点放进网页
        sleep(400);
        long begin = System.currentTimeMillis();
        if (!ownForeground("Alt+F4")) { // 这个组合键绝不能发到别的程序
            return "跳过:演示窗口不在前台,不发送 Alt+F4";
        }
        burst(robot, () -> {
            // 四个事件连着发:宿主一关前台就换了程序,隔着延时发的"松开"会被丢弃,Alt 就一直被按着
            robot.keyPress(KeyEvent.VK_ALT);
            robot.keyPress(KeyEvent.VK_F4);
            robot.keyRelease(KeyEvent.VK_F4);
            robot.keyRelease(KeyEvent.VK_ALT);
        });
        hostClosed[0] = waitFor(plugin::isDisposed, 5000);
        if (!hostClosed[0]) {
            boolean collapsed = waitFor(() -> !plugin.isExpanded(), 3000);
            boolean[] open = {false};
            display.syncExec(() -> open[0] = !shell.isDisposed());
            return "独立窗口模式下 Alt+F4 关闭的是面板窗口 面板已收起=" + collapsed + " 宿主窗口仍在=" + open[0];
        }
        boolean stopped = waitFor(() -> plugin.getBaseUrl() == null
                && (settings.home == null || !backendProcessAlive(settings.home)), 15000);
        return "焦点在页面里按 Alt+F4 关闭宿主窗口 插件已释放且后端已停止=" + stopped
                + ",耗时 " + (System.currentTimeMillis() - begin) + "ms";
    }

    // ---------- 嵌入状态 ----------

    /** 宿主与叠放窗口的几何关系;坐标都是屏幕上的物理像素 */
    private static final class Geometry {
        Rectangle client;           // 宿主客户区
        Rectangle ball;             // 悬浮球窗口,不可见时为 null
        boolean ballEmbedded;       // 是宿主窗口内部的子窗口
        Rectangle panel;            // 功能面板窗口,不可见时为 null
        boolean panelEmbedded;
        /** 悬浮球在面板之上;嵌入时还要求它上面没有别的窗口(叠放窗口与宿主的控件同级) */
        boolean ballAbovePanel;
    }

    private static Geometry geometry(Display display, Shell host) {
        Geometry[] result = new Geometry[1];
        display.syncExec(() -> result[0] = geometry(host));
        return result[0];
    }

    private static Geometry geometry(Shell host) { // UI 线程
        Geometry g = new Geometry();
        org.eclipse.swt.graphics.Point origin = host.toDisplay(0, 0);
        Rectangle area = host.getClientArea();
        g.client = new Rectangle(origin.x, origin.y, area.width, area.height);
        Shell ball = overlay(host, true);
        Shell panel = overlay(host, false);
        if (ball != null) {
            g.ball = ball.getBounds();
            g.ballEmbedded = embedded(ball, host);
        }
        if (panel != null) {
            g.panel = panel.getBounds();
            g.panelEmbedded = embedded(panel, host);
        }
        if (ball != null && panel != null) {
            long ballLayer = layerHandle(ball);
            long panelLayer = layerHandle(panel);
            // 独立窗口之间可能夹着别的窗口(输入法、提示等),只要求悬浮球在面板之上
            g.ballAbovePanel = embedded(ball, host)
                    ? OS.GetWindow(panelLayer, OS.GW_HWNDPREV) == ballLayer
                            && OS.GetWindow(ballLayer, OS.GW_HWNDPREV) == 0
                    : above(ballLayer, panelLayer);
        }
        return g;
    }

    /** 宿主当前可见的叠放窗口:悬浮圆(带工具提示)或功能面板;UI 线程调用 */
    private static Shell overlay(Shell host, boolean ball) {
        for (Shell child : host.getShells()) {
            if (!child.isDisposed() && child.isVisible() && (child.getToolTipText() != null) == ball) {
                return child;
            }
        }
        return null;
    }

    /** window 是否已嵌入 host 窗口内部(而不是独立的 owned 窗口) */
    private static boolean embedded(Shell window, Shell host) {
        return window != null && (OS.GetWindowLongPtr(window.handle, OS.GWL_STYLE) & OS.WS_CHILD) != 0
                && OS.GetAncestor(window.handle, OS.GA_ROOT) == host.handle;
    }

    /**
     * 叠放窗口里与宿主自己的控件同级、用来比较先后顺序的那个窗口。
     * 嵌入的叠放窗口挂在一个不属于 SWT 的父窗口下,那个父窗口才与宿主的控件同级。
     */
    private static long layerHandle(Shell overlay) {
        return (OS.GetWindowLongPtr(overlay.handle, OS.GWL_STYLE) & OS.WS_CHILD) != 0
                ? OS.GetParent(overlay.handle) : overlay.handle;
    }

    /** 屏幕坐标里的窗口矩形 */
    private static Rectangle nativeBounds(long window) {
        org.eclipse.swt.internal.win32.RECT rect = new org.eclipse.swt.internal.win32.RECT();
        OS.GetWindowRect(window, rect);
        return new Rectangle(rect.left, rect.top, rect.right - rect.left, rect.bottom - rect.top);
    }

    /**
     * 宿主窗口的直接子窗口里,不属于任何 SWT 控件的个数。
     * 嵌入用的垫片窗口在插件工作期间算在这里(应为 2:悬浮圆、功能面板),插件释放后应为 0。
     */
    private static int orphanChildWindows(Display display, Shell host) {
        int[] count = {0};
        display.syncExec(() -> {
            for (long child = OS.GetWindow(host.handle, OS.GW_CHILD); child != 0;
                    child = OS.GetWindow(child, OS.GW_HWNDNEXT)) {
                if (display.findWidget(child) == null) {
                    count[0]++;
                }
            }
        });
        return count[0];
    }

    /** 窗口已不存在、已隐藏,或被移到了屏幕外 */
    private static boolean offScreen(long window) {
        return window == 0 || !OS.IsWindowVisible(window) || nativeBounds(window).x < -10000;
    }

    private static boolean inside(Rectangle outer, Rectangle inner) {
        return inner != null && outer.contains(inner.x, inner.y)
                && outer.contains(inner.x + inner.width - 1, inner.y + inner.height - 1);
    }

    /** rect 相对于 origin 左上角的位置 */
    private static Rectangle relative(Rectangle origin, Rectangle rect) {
        return rect == null ? null : new Rectangle(rect.x - origin.x, rect.y - origin.y, rect.width, rect.height);
    }

    /** 各窗口的位置与大小,写成 "客户区 1634x1103;面板 1600x789@20,15;悬浮球 75x75@1244,815" */
    private static String layout(Geometry g) {
        return "客户区 " + g.client.width + "x" + g.client.height
                + ";面板 " + at(g.client, g.panel)
                + ";悬浮球 " + at(g.client, g.ball);
    }

    private static String at(Rectangle origin, Rectangle rect) {
        if (rect == null) return "无";
        Rectangle r = relative(origin, rect);
        return r.width + "x" + r.height + "@" + r.x + "," + r.y;
    }

    /** above 在 z 序中是否位于 below 之上 */
    private static boolean above(long above, long below) {
        for (long window = OS.GetWindow(below, OS.GW_HWNDPREV); window != 0;
                window = OS.GetWindow(window, OS.GW_HWNDPREV)) {
            if (window == above) return true;
        }
        return false;
    }

    private static String className(long window) {
        char[] name = new char[64];
        int length = OS.GetClassName(window, name, name.length);
        return length <= 0 ? "" : new String(name, 0, length);
    }

    /** 宿主平移、缩小再恢复:叠放窗口要跟着走、留在客户区内、随之调整大小,最后回到原位 */
    private static String hostMoveResize(Display display, Shell shell, Settings settings) throws InterruptedException {
        Geometry before = geometry(display, shell);
        Rectangle[] original = new Rectangle[1];
        display.syncExec(() -> {
            original[0] = shell.getBounds();
            shell.setBounds(original[0].x - 120, original[0].y - 80, original[0].width, original[0].height);
        });
        sleep(600);
        Geometry moved = geometry(display, shell);
        boolean ballFollowed = relative(moved.client, moved.ball).equals(relative(before.client, before.ball));
        boolean panelFollowed = relative(moved.client, moved.panel).equals(relative(before.client, before.panel));

        display.syncExec(() -> shell.setBounds(original[0].x - 120, original[0].y - 80,
                original[0].width - 240, original[0].height - 200));
        sleep(600);
        Geometry shrunk = geometry(display, shell);
        snapshot(display, shell, settings, "2b-host-shrunk");

        display.syncExec(() -> shell.setBounds(original[0]));
        sleep(600);
        Geometry back = geometry(display, shell);
        boolean panelBesideBall = back.panel != null && back.ball != null && !back.panel.intersects(back.ball);
        return "宿主平移时悬浮球和面板跟随=" + ballFollowed + "/" + panelFollowed
                + " 宿主缩小后仍在客户区内=" + inside(shrunk.client, shrunk.ball) + "/" + inside(shrunk.client, shrunk.panel)
                + " 面板随之缩小=" + (shrunk.panel != null && (shrunk.panel.width < before.panel.width
                || shrunk.panel.height < before.panel.height))
                + " 恢复后仍在客户区内=" + inside(back.client, back.ball) + "/" + inside(back.client, back.panel)
                + " 面板仍贴着悬浮球=" + panelBesideBall;
    }

    /**
     * 宿主最小化再还原:叠放窗口随宿主一起离开屏幕,还原后仍在原处。
     * 另外验证最小化期间收起也要生效——独立窗口模式下面板此时被系统隐藏,收起不能因此被跳过。
     */
    private static String minimizeRestore(Display display, Shell shell, Settings settings, FundAnalysisPlugin plugin)
            throws InterruptedException {
        long[] handles = new long[2];
        Rectangle[] before = new Rectangle[1];
        display.syncExec(() -> {
            Shell ball = overlay(shell, true);
            Shell panel = overlay(shell, false);
            handles[0] = ball == null ? 0 : ball.handle;
            handles[1] = panel == null ? 0 : panel.handle;
            before[0] = panel == null ? null : panel.getBounds();
            shell.setMinimized(true);
        });
        sleep(800);
        // 嵌入的叠放窗口是宿主的子窗口,随宿主一起被移到屏幕外;独立窗口则是被系统隐藏
        boolean ballOffScreen = offScreen(handles[0]);
        boolean panelOffScreen = offScreen(handles[1]);
        display.syncExec(() -> {
            shell.setMinimized(false);
            shell.forceActive();
        });
        sleep(1000);
        Geometry g = geometry(display, shell);
        snapshot(display, shell, settings, "2c-restored");

        display.syncExec(() -> shell.setMinimized(true));
        sleep(600);
        plugin.collapse();
        sleep(600);
        display.syncExec(() -> {
            shell.setMinimized(false);
            shell.forceActive();
        });
        sleep(800);
        boolean stayedHidden = !plugin.isExpanded() && geometry(display, shell).panel == null;
        // 重新展开,后面的步骤继续用;悬浮球和面板都必须还在宿主客户区里(没有停在最小化时的屏幕外)
        new Thread(plugin::expand, "demo-background").start();
        sleep(1500);
        Geometry again = geometry(display, shell);
        return "最小化期间悬浮球和面板离开屏幕=" + ballOffScreen + "/" + panelOffScreen
                + " 还原后面板仍在客户区内=" + inside(g.client, g.panel)
                + " 且位置不变=" + (g.panel != null && g.panel.equals(before[0]))
                + " 层级正确=" + g.ballAbovePanel
                + " 最小化期间收起、还原后面板没有再出现=" + stayedHidden
                + " 再次展开后悬浮球和面板都在宿主客户区内=" + inside(again.client, again.ball) + "/"
                + inside(again.client, again.panel)
                + " 页面仍在=" + evaluate(display, "document.title");
    }

    /**
     * 嵌入模式:宿主后来创建或抬升的控件会盖在叠放窗口之上,插件应把叠放窗口重新提到前面。
     * 独立窗口模式:键盘焦点进入页面时系统会把面板提到悬浮圆之上,插件应把悬浮圆重新压回去。
     */
    private static String keepAbove(Display display, Shell shell, Settings settings) throws InterruptedException {
        Shell[] panel = new Shell[1];
        Shell[] ball = new Shell[1];
        Label[] intruder = new Label[1];
        boolean[] coveredAtFirst = {false};
        display.syncExec(() -> {
            panel[0] = overlay(shell, false);
            ball[0] = overlay(shell, true);
            intruder[0] = new Label(shell, SWT.BORDER);
            GridData excluded = new GridData(); // 不参与宿主自己的布局
            excluded.exclude = true;
            intruder[0].setLayoutData(excluded);
            intruder[0].setText("宿主后来创建的控件");
            Rectangle area = shell.getClientArea();
            intruder[0].setBounds(0, 0, area.width, area.height);
            // 宿主的控件被明确抬到最上,才会盖住叠放窗口(新建的控件默认在最下)
            intruder[0].moveAbove(null);
            coveredAtFirst[0] = panel[0] != null && above(intruder[0].handle, layerHandle(panel[0]));
        });
        sleep(900); // 超过插件的层级检查间隔
        boolean stillCovered = panel[0] != null && above(intruder[0].handle, layerHandle(panel[0]));
        boolean ballCovered = ball[0] != null && above(intruder[0].handle, layerHandle(ball[0]));
        Geometry g = geometry(display, shell);
        snapshot(display, shell, settings, "2d-keep-above");
        display.syncExec(() -> {
            intruder[0].dispose();
            shell.layout(true);
        });
        sleep(300);
        if (panel[0] == null || ball[0] == null) {
            return "没有找到叠放窗口";
        }
        if (!embedded(panel[0], shell)) {
            // 用"把面板提到最上"模拟键盘焦点进入页面后系统对它的抬升
            display.syncExec(() -> panel[0].moveAbove(null));
            boolean covered = above(panel[0].handle, ball[0].handle);
            sleep(900); // 超过插件的层级检查间隔
            return "独立窗口模式:面板被提到悬浮圆之上=" + covered
                    + " 稍后悬浮圆重新压回面板之上=" + geometry(display, shell).ballAbovePanel;
        }
        return "宿主把控件抬到最上后一度盖住面板=" + coveredAtFirst[0] + " 稍后面板和悬浮球重新压到它上面="
                + (!stillCovered && !ballCovered) + " 层级正确=" + g.ballAbovePanel;
    }

    // ---------- 真实鼠标键盘事件 ----------

    private static final int DRAG_X = 220; // 拖动距离(AWT 逻辑像素)
    private static final int DRAG_Y = 140;
    private static final int LEFT = InputEvent.getMaskForButton(MouseEvent.BUTTON1);
    private static final int RIGHT = InputEvent.getMaskForButton(MouseEvent.BUTTON3);

    /** 悬浮圆的右键菜单是否正在显示 */
    private static boolean ballMenuVisible(Display display, Shell host) {
        boolean[] result = {false};
        display.syncExec(() -> {
            for (Shell child : host.getShells()) {
                Menu menu = child.getMenu();
                if (!child.isDisposed() && menu != null && !menu.isDisposed() && menu.isVisible()) {
                    result[0] = true;
                }
            }
        });
        return result[0];
    }

    /** AWT 逻辑坐标相对 SWT 物理像素的缩放 */
    private static double awtScale() {
        return GraphicsEnvironment.getLocalGraphicsEnvironment().getDefaultScreenDevice()
                .getDefaultConfiguration().getDefaultTransform().getScaleX();
    }

    /** SWT 物理像素 → AWT 逻辑坐标 */
    private static Point toAwt(int x, int y) {
        double scale = awtScale();
        return new Point((int) Math.round(x / scale), (int) Math.round(y / scale));
    }

    /**
     * 只量悬浮球的拖动流畅度(页面收起、展开各一次)和页面的绘制帧率,然后退出。
     * 不占用鼠标键盘;量的时候演示窗口会暂时盖在最上面,约 20 秒。配合 {@code --floating} 量独立窗口模式。
     */
    private static void runDragTest(Display display, Shell shell, FundAnalysisPlugin plugin, Settings settings) {
        try {
            sleep(1500);
            if (settings.shots != null) {
                step("DRAG0 " + startupProbe(display, shell, settings.shots));
            }
            // 内容区重绘很慢时,页面收起也要把球拖到内容区上面去量
            step("DRAG1 拖动流畅度(页面收起) " + dragProfile(display, shell, screenRobot(), settings.heavyHost));
            step("DRAG1a 拖动之后屏幕上的悬浮球 "
                    + visibleOnScreen(display, shell, settings.shots == null ? null : "ball-after-drag", settings.shots));

            new Thread(plugin::expand, "demo-background").start();
            boolean expanded = waitFor(plugin::isExpanded, 30_000);
            sleep(2500);
            step("DRAG2 页面展开=" + expanded);
            step("DRAG3 拖动流畅度(页面展开,悬在页面上) " + dragProfile(display, shell, screenRobot(), true));
            step("DRAG3a 拖动之后屏幕上的悬浮球 " + visibleOnScreen(display, shell, null, null));
            step("DRAG4 页面绘制帧率 静止时 " + pageFrameRate(display, false)
                    + " | 连续重绘时 " + pageFrameRate(display, true));
            if (settings.shots != null) {
                saveBallPreview(display, plugin, settings.shots);
            }
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            step("ABORTED 被中断");
        } catch (AWTException e) {
            step("ABORTED 无法截屏: " + e);
        } catch (IOException | RuntimeException | ReflectiveOperationException e) {
            step("ABORTED " + e);
            e.printStackTrace(System.out);
        } finally {
            display.asyncExec(shell::dispose);
        }
    }

    /**
     * 把屏幕上实际显示出来的悬浮球截下来(连同周围一点背景)。
     * 截之前让演示窗口盖在最上面,截完恢复;只截悬浮球附近的那一小块,那块地方要是被别的程序挡着就不截。
     *
     * @param name 不为 null 时把截图放大 4 倍存成 name-4x.png
     * @return 截到的画面(物理分辨率);没截到返回 null
     */
    private static BufferedImage ballOnScreen(Display display, Shell shell, String name, Path dir)
            throws AWTException, InterruptedException, IOException {
        long[] flags = new long[1];
        Rectangle[] area = new Rectangle[1];
        display.syncExec(() -> {
            Shell ball = overlay(shell, true);
            org.eclipse.swt.graphics.Point at = ball.toDisplay(0, 0); // 悬浮球的位置是相对宿主客户区的,换成屏幕坐标
            area[0] = new Rectangle(at.x, at.y, ball.getBounds().width, ball.getBounds().height);
            flags[0] = OS.GetWindowLongPtr(shell.handle, OS.GWL_EXSTYLE);
            OS.SetWindowPos(shell.handle, OS.HWND_TOPMOST, 0, 0, 0, 0,
                    OS.SWP_NOMOVE | OS.SWP_NOSIZE | OS.SWP_NOACTIVATE);
        });
        try {
            sleep(400);
            double scale = awtScale();
            int margin = (int) Math.round(16 * scale); // 四周多截一点背景
            Point corner = toAwt(area[0].x - margin, area[0].y - margin);
            java.awt.Rectangle shot = new java.awt.Rectangle(corner.x, corner.y,
                    (int) Math.round((area[0].width + margin * 2) / scale),
                    (int) Math.round((area[0].height + margin * 2) / scale));
            // 只截主显示器范围内的部分
            shot = shot.intersection(new java.awt.Rectangle(Toolkit.getDefaultToolkit().getScreenSize()));
            if (shot.isEmpty()) {
                step("屏幕上的悬浮球:不在屏幕上,跳过");
                return null;
            }
            // 只截自己的窗口:那块地方要是被别的程序挡着,就不截(别把别人的画面存下来)
            long me = ProcessHandle.current().pid();
            long[] there = new long[1];
            java.awt.Rectangle region = shot;
            display.syncExec(() -> {
                org.eclipse.swt.internal.win32.POINT pt = new org.eclipse.swt.internal.win32.POINT();
                pt.x = (int) Math.round(region.getCenterX() * scale);
                pt.y = (int) Math.round(region.getCenterY() * scale);
                there[0] = pidOf(OS.WindowFromPoint(pt));
            });
            if (there[0] != me) {
                step("屏幕上的悬浮球:那块地方被别的程序挡着(窗口属于进程 " + there[0] + ",本进程是 " + me + "),不截");
                return null;
            }
            MultiResolutionImage capture = screenRobot().createMultiResolutionScreenCapture(shot);
            BufferedImage image = (BufferedImage) capture.getResolutionVariants().stream()
                    .max(Comparator.comparingDouble(value -> value.getWidth(null))).orElseThrow();
            if (name != null) {
                BufferedImage zoomed = new BufferedImage(image.getWidth() * 4, image.getHeight() * 4,
                        BufferedImage.TYPE_INT_RGB);
                Graphics2D graphics = zoomed.createGraphics();
                graphics.setRenderingHint(RenderingHints.KEY_INTERPOLATION,
                        RenderingHints.VALUE_INTERPOLATION_NEAREST_NEIGHBOR);
                graphics.drawImage(image, 0, 0, zoomed.getWidth(), zoomed.getHeight(), null);
                graphics.dispose();
                Path file = dir.resolve(name + "-4x.png");
                ImageIO.write(zoomed, "png", file.toFile());
                step("屏幕上的悬浮球(物理分辨率放大 4 倍)已存 " + file);
            }
            return image;
        } finally {
            display.syncExec(() -> {
                if ((flags[0] & OS.WS_EX_TOPMOST) == 0) {
                    OS.SetWindowPos(shell.handle, OS.HWND_NOTOPMOST, 0, 0, 0, 0,
                            OS.SWP_NOMOVE | OS.SWP_NOSIZE | OS.SWP_NOACTIVATE);
                }
            });
        }
    }

    /**
     * 悬浮球刚显示出来时画到屏幕上没有;没画上的话,依次试几种重绘方式,看哪一种能把它画上去。
     * 每一步之后截一张图,报"圆面像素"数(圆面和字标显示出来了才有)。
     */
    private static String startupProbe(Display display, Shell shell, Path dir)
            throws AWTException, InterruptedException, IOException {
        long[] ball = new long[1];
        long[] carrier = new long[1];
        display.syncExec(() -> {
            Shell overlay = overlay(shell, true);
            ball[0] = overlay.handle;
            carrier[0] = layerHandle(overlay);
        });
        StringBuilder report = new StringBuilder("刚启动时圆面像素=");
        report.append(inked(ballOnScreen(display, shell, "ball-0-startup", dir)));
        display.syncExec(() -> OS.InvalidateRect(ball[0], null, false)); // 走消息循环的普通重绘
        sleep(300);
        report.append(" 让悬浮球窗口重绘(经消息循环)后=").append(inked(ballOnScreen(display, shell, null, null)));
        display.syncExec(() -> OS.RedrawWindow(ball[0], null, 0, OS.RDW_INVALIDATE | OS.RDW_UPDATENOW));
        report.append(" 立即重绘悬浮球窗口后=").append(inked(ballOnScreen(display, shell, null, null)));
        display.syncExec(() -> OS.RedrawWindow(carrier[0], null, 0,
                OS.RDW_INVALIDATE | OS.RDW_ERASE | OS.RDW_UPDATENOW | OS.RDW_ALLCHILDREN));
        report.append(" 立即重绘垫片窗口(含子窗口)后=")
                .append(inked(ballOnScreen(display, shell, "ball-0-redrawn", dir)));
        return report.toString();
    }

    /**
     * 屏幕上的悬浮球显示得对不对:数一数截到的画面里属于悬浮球圆面的像素,再强制重绘一次看会不会变——
     * 变了说明重绘之前屏幕上的内容是旧的或者缺的。截不到(被别的程序挡着)时如实说明。
     *
     * @param name 不为 null 时把截图存成 name-4x.png
     */
    private static String visibleOnScreen(Display display, Shell shell, String name, Path dir)
            throws AWTException, InterruptedException, IOException {
        BufferedImage before = ballOnScreen(display, shell, name, dir);
        if (before == null) return "没截到(见上)";
        int shown = inked(before);
        long[] carrier = new long[1];
        display.syncExec(() -> carrier[0] = layerHandle(overlay(shell, true)));
        display.syncExec(() -> OS.RedrawWindow(carrier[0], null, 0,
                OS.RDW_INVALIDATE | OS.RDW_ERASE | OS.RDW_UPDATENOW | OS.RDW_ALLCHILDREN));
        return "圆面像素=" + shown + " 强制重绘后=" + inked(ballOnScreen(display, shell, null, null));
    }

    /** 画面里属于悬浮球圆面的像素数(墨色或薄荷色):圆面和字标显示出来了才有;没截到返回 -1 */
    private static int inked(BufferedImage image) {
        if (image == null) return -1;
        int count = 0;
        for (int y = 0; y < image.getHeight(); y++) {
            for (int x = 0; x < image.getWidth(); x++) {
                if (isBallPixel(image.getRGB(x, y))) count++;
            }
        }
        return count;
    }

    /**
     * 把悬浮球三个状态的外观按屏幕上的样子(裁成同样的圆形)各画在浅色、深色背景上,
     * 存成原尺寸和 4 倍放大两张图。开发时用来看效果,配合 {@code --shots} 使用。
     */
    private static void saveBallPreview(Display display, FundAnalysisPlugin plugin, Path dir)
            throws IOException, ReflectiveOperationException {
        ImageData[] looks = new ImageData[3];
        display.syncExec(() -> {
            try {
                Field ballField = plugin.getClass().getDeclaredField("ball");
                ballField.setAccessible(true);
                Object ball = ballField.get(plugin);
                Field imagesField = ball.getClass().getDeclaredField("images");
                imagesField.setAccessible(true);
                org.eclipse.swt.graphics.Image[] images = (org.eclipse.swt.graphics.Image[]) imagesField.get(ball);
                for (int i = 0; i < looks.length; i++) {
                    looks[i] = images[i].getImageData();
                }
            } catch (ReflectiveOperationException e) {
                throw new IllegalStateException(e);
            }
        });
        int size = looks[0].width;
        int cell = size + 16;
        Files.createDirectories(dir);
        for (int zoom : new int[] {1, 4}) {
            BufferedImage sheet = new BufferedImage(cell * looks.length * zoom, cell * 2 * zoom,
                    BufferedImage.TYPE_INT_RGB);
            Graphics2D graphics = sheet.createGraphics();
            graphics.setRenderingHint(RenderingHints.KEY_RENDERING, RenderingHints.VALUE_RENDER_QUALITY);
            graphics.setRenderingHint(RenderingHints.KEY_ANTIALIASING, RenderingHints.VALUE_ANTIALIAS_OFF);
            graphics.setRenderingHint(RenderingHints.KEY_INTERPOLATION,
                    zoom == 1 ? RenderingHints.VALUE_INTERPOLATION_NEAREST_NEIGHBOR
                            : RenderingHints.VALUE_INTERPOLATION_BICUBIC);
            for (int row = 0; row < 2; row++) {
                for (int state = 0; state < looks.length; state++) {
                    int offsetX = state * cell * zoom + 8 * zoom;
                    int offsetY = row * cell * zoom + 8 * zoom;
                    graphics.setColor(new Color(row == 0 ? 0xF0F0F0 : 0x202124));
                    graphics.fillRect(state * cell * zoom, row * cell * zoom, cell * zoom, cell * zoom);
                    BufferedImage look = new BufferedImage(size, size, BufferedImage.TYPE_INT_RGB);
                    for (int y = 0; y < size; y++) {
                        for (int x = 0; x < size; x++) {
                            int pixel = looks[state].getPixel(x, y); // 0x00BBGGRR
                            look.setRGB(x, y, ((pixel & 0xFF) << 16) | (pixel & 0xFF00) | ((pixel >> 16) & 0xFF));
                        }
                    }
                    // 与窗口区域相同的内接正多边形(圆心在窗口正中,半径是直径的一半)
                    Polygon circle = new Polygon();
                    int centre = size / 2;
                    int radius = (size - 2 * Math.max(1, Math.round((float) (2 * awtScale())))) / 2;
                    for (int i = 0; i < 120; i++) {
                        double angle = 2 * Math.PI * i / 120;
                        circle.addPoint(offsetX + centre * zoom + (int) Math.round(radius * zoom * Math.cos(angle)),
                                offsetY + centre * zoom + (int) Math.round(radius * zoom * Math.sin(angle)));
                    }
                    Shape previous = graphics.getClip();
                    graphics.setClip(circle);
                    graphics.drawImage(look, offsetX, offsetY, size * zoom, size * zoom, null);
                    graphics.setClip(previous);
                }
            }
            graphics.dispose();
            Path file = dir.resolve("ball-" + zoom + "x.png");
            ImageIO.write(sheet, "png", file.toFile());
            step("悬浮球外观(上排浅色背景、下排深色背景;左起常态、悬停、按下)已存 " + file);
        }
    }

    /** 截屏用的 Robot(只截屏,不发任何输入) */
    private static Robot screenRobot() throws AWTException {
        if (capturer == null) {
            capturer = new Robot();
        }
        return capturer;
    }

    private static Robot capturer;

    // ---------- 拖动流畅度 ----------

    /**
     * 悬浮球圆面的屏幕像素(AWT 逻辑分辨率下取色)。改了悬浮球的外观就改这里,只要能把球从背景里认出来:
     * 现在的外观是墨色圆面(略偏蓝的深灰)加一枚薄荷色的小圆点。
     */
    private static boolean isBallPixel(int rgb) {
        int r = (rgb >> 16) & 0xFF;
        int g = (rgb >> 8) & 0xFF;
        int b = rgb & 0xFF;
        boolean ink = r >= 16 && r <= 85 && g - r >= 1 && g - r <= 12 && b - g >= 3 && b - g <= 14;
        boolean mint = g > 170 && g - r > 100 && b > 120 && b < g;
        return ink || mint;
    }

    /**
     * 量悬浮球拖动时跟不跟手。不用真的鼠标:在界面线程上按插件拖动悬浮球时的做法
     * (见 OverlayWindow.apply)一步步挪它的窗口,与真实拖动一样由界面线程逐个处理——
     * 所以不占用鼠标,演示窗口不在前台也能量。
     *
     * <ul>
     *   <li>窗口位置:另一个线程高频读悬浮球窗口的位置——界面线程每处理一步它才变,
     *       所以"每秒更新次数"就是界面线程实际挪动悬浮球的频率;每一次变化距它那一步请求发出去过了多久,
     *       最长的一次就是界面线程最忙不过来的时候</li>
     *   <li>屏幕画面:拖动途中连续截取悬浮球经过的那一条。悬浮球挪走后露出来的地方要由底下的内容重绘,
     *       没重绘之前留着旧画面——量球身后连着多长的旧画面,就是拖影</li>
     * </ul>
     *
     * @param overPage true 时先向上拖进功能页面里,再在页面上横向往返(下面是浏览器视图,最容易卡);
     *                 false 时在悬浮球当前这一行横向往返
     */
    private static String dragProfile(Display display, Shell shell, Robot robot, boolean overPage)
            throws InterruptedException {
        Geometry g = geometry(display, shell);
        Rectangle ball = g.ball;
        double scale = awtScale();
        Point from = toAwt(ball.x + ball.width / 2, ball.y + ball.height / 2);
        int ballPx = (int) Math.round(ball.width / scale);
        // 向左拖出去再原路拖回来,不出宿主客户区
        int travel = Math.min(300, (int) Math.round((ball.x - g.client.x) / scale) - 20);
        // 向上拖进页面的距离:要把整个球带进面板里
        int up = overPage
                ? Math.min(150, (int) Math.round((ball.y + ball.height / 2 - g.client.y) / scale) - 20)
                : 0;
        if (travel < 40 || (overPage && up < 60)) {
            return "可拖动的距离不够,跳过";
        }
        java.awt.Rectangle band = new java.awt.Rectangle(from.x - travel - ballPx / 2 - 12,
                from.y - up - ballPx / 2 - 10, travel + ballPx + 24, ballPx + 20);
        int bandX = (int) Math.round(band.x * scale); // 这一条在屏幕上的物理像素横坐标
        // 可见的圆与悬浮球窗口四边的留白(FloatingBall:96 DPI 下 2px);圆画在窗口正中,圆外露不出旧画面,从圆的边缘量起
        int padPx = Math.max(1, Math.round((float) (2 * scale)));
        int inset = (int) Math.round(padPx / scale);

        BallMover mover = new BallMover(display, shell, ball.width, ball.height);
        long window = mover.layer;
        int startX = ball.x - g.client.x; // 悬浮球相对宿主客户区的位置(物理像素)
        int startY = ball.y - g.client.y;
        int upPx = (int) Math.round(up * scale);
        int travelPx = (int) Math.round(travel * scale);

        List<long[]> positions = Collections.synchronizedList(new ArrayList<>());
        List<Long> posts = new ArrayList<>(); // 每一步挪动请求发出去的时刻
        AtomicBoolean sampling = new AtomicBoolean(true);
        Thread sampler = new Thread(null, () -> {
            org.eclipse.swt.internal.win32.RECT rect = new org.eclipse.swt.internal.win32.RECT();
            long next = 0;
            while (sampling.get()) {
                long now = System.nanoTime();
                if (now >= next) {
                    OS.GetWindowRect(window, rect);
                    positions.add(new long[]{now, rect.left, rect.top});
                    next = now + 300_000; // 约每 0.3 毫秒读一次
                }
                Thread.onSpinWait();
            }
        }, "demo-drag-sampler");
        sampler.setDaemon(true);
        sampler.start();

        long[] previousLeft = new long[1]; // 上一次量拖影时悬浮球窗口的横坐标(AWT 逻辑像素)
        long[] trail = new long[3];        // 拖影总长, 最长, 量到的帧数
        long pressedAt;
        long lastMoveAt = 0;
        try {
            sleep(300); // 等窗口到了最上面、画面稳定
            // 这一侧悬浮球开始时不在这一条里:先记下原来的画面,之后凡是和它不一样的像素都是没被重绘掉的旧画面
            int[] base = overPage ? captureBaseline(robot, band) : new int[0];
            pressedAt = System.nanoTime();
            for (int i = 1; overPage && i <= 20; i++) { // 先向上进入页面
                sleep(4);
                posts.add(mover.to(startX, startY - upPx * i / 20));
            }
            sleep(40);
            previousLeft[0] = ballLeft(window, bandX, scale);
            for (int pass = 0; pass < 2; pass++) {
                for (int i = 1; i <= 120; i++) {
                    sleep(4);
                    posts.add(mover.to(startX - (pass == 0 ? travelPx * i / 120 : travelPx - travelPx * i / 120),
                            startY - upPx));
                    if (i % 2 == 0) {
                        measureTrail(robot, window, band, bandX, scale, base, inset, ballPx, previousLeft, trail);
                    }
                }
            }
            for (int i = 1; overPage && i <= 20; i++) { // 回到原处
                sleep(4);
                posts.add(mover.to(startX, startY - upPx + upPx * i / 20));
            }
            lastMoveAt = System.nanoTime();
            sleep(600); // 留出时间看排着的挪动多久能做完
        } finally {
            sampling.set(false);
            sampler.join();
            display.syncExec(() -> {
                mover.now(startX, startY); // 保险起见放回原处(插件记的位置没变)
                OS.SetWindowPos(shell.handle, OS.HWND_NOTOPMOST, 0, 0, 0, 0,
                        OS.SWP_NOMOVE | OS.SWP_NOSIZE | OS.SWP_NOACTIVATE);
            });
        }
        return describe(profile(positions, pressedAt, lastMoveAt, posts), trail);
    }

    /**
     * 按插件拖动悬浮球时的做法挪动悬浮球窗口(见 OverlayWindow.apply)。
     * 嵌入时挪的是与宿主控件同级的垫片窗口,里面的悬浮球窗口铺满它、大小没变时不再重复摆放;
     * 独立窗口模式下悬浮球是贴着宿主的独立窗口,直接挪它。
     */
    private static final class BallMover {
        final Display display;
        /** 被挪动的那个窗口:嵌入时是垫片窗口,否则是悬浮球窗口自己 */
        final long layer;
        final long window;
        final boolean child;
        final int originX;
        final int originY;
        final int width;
        final int height;
        int filledWidth = -1;
        int filledHeight = -1;

        BallMover(Display display, Shell shell, int width, int height) {
            this.display = display;
            this.width = width;
            this.height = height;
            long[] handles = new long[2];
            boolean[] childFlag = new boolean[1];
            int[] origin = new int[2];
            display.syncExec(() -> {
                Shell ball = overlay(shell, true);
                handles[0] = ball.handle;
                handles[1] = layerHandle(ball);
                childFlag[0] = embedded(ball, shell);
                org.eclipse.swt.graphics.Point at = shell.toDisplay(0, 0);
                origin[0] = at.x;
                origin[1] = at.y;
                // 拖影靠截屏来量:量的时候让演示窗口盖在最上面,被别的窗口挡住就量不到(dragProfile 结束时恢复)
                OS.SetWindowPos(shell.handle, OS.HWND_TOPMOST, 0, 0, 0, 0,
                        OS.SWP_NOMOVE | OS.SWP_NOSIZE | OS.SWP_NOACTIVATE);
            });
            this.window = handles[0];
            this.layer = handles[1];
            this.child = childFlag[0];
            this.originX = origin[0];
            this.originY = origin[1];
        }

        /** 把悬浮球挪到相对宿主客户区的 (x, y):投到界面线程上执行,返回请求发出去的时刻 */
        long to(int x, int y) {
            display.asyncExec(() -> now(x, y));
            return System.nanoTime();
        }

        void now(int x, int y) {
            int flags = OS.SWP_NOZORDER | OS.SWP_NOACTIVATE;
            if (child) {
                OS.SetWindowPos(layer, 0, x, y, width, height, flags);
                if (filledWidth != width || filledHeight != height) {
                    OS.SetWindowPos(window, 0, 0, 0, width, height, flags);
                    filledWidth = width;
                    filledHeight = height;
                }
            } else {
                OS.SetWindowPos(window, 0, originX + x, originY + y, width, height, flags);
            }
        }
    }

    /** 拖动前截取 band 这一条,记下每个像素原来的颜色(这时悬浮球不在这一条里) */
    private static int[] captureBaseline(Robot robot, java.awt.Rectangle band) {
        BufferedImage image = robot.createScreenCapture(band);
        int width = image.getWidth();
        int height = image.getHeight();
        int[] base = new int[width * height];
        for (int y = 0; y < height; y++) {
            for (int x = 0; x < width; x++) {
                base[y * width + x] = image.getRGB(x, y);
            }
        }
        return base;
    }

    /** 拖动途中量一帧:悬浮球窗口挪动了的话,量它身后拖着多长的旧画面 */
    private static void measureTrail(Robot robot, long window, java.awt.Rectangle band, int bandX, double scale,
            int[] base, int inset, int ballPx, long[] previousLeft, long[] trail) {
        int left = ballLeft(window, bandX, scale);
        boolean movingLeft = left < previousLeft[0];
        if (left != previousLeft[0]) {
            int length = captureTrail(robot, band, base, left, inset, ballPx, movingLeft);
            if (length >= 0) {
                trail[0] += length;
                trail[1] = Math.max(trail[1], length);
                trail[2]++;
            }
        }
        previousLeft[0] = left;
    }

    /** 悬浮球窗口左边在 band 里的横坐标(AWT 逻辑像素) */
    private static int ballLeft(long window, int bandX, double scale) {
        org.eclipse.swt.internal.win32.RECT rect = new org.eclipse.swt.internal.win32.RECT();
        OS.GetWindowRect(window, rect);
        return (int) Math.round((rect.left - bandX) / scale);
    }

    /**
     * 截取 band 这一条,从可见的圆靠后的那一侧往外数连着多长的旧画面(像素列数)。
     * 悬浮球正中不是主色说明画面和窗口位置没对上(截图期间球已经挪走),这一帧不算,返回 -1。
     *
     * @param left       悬浮球窗口左边在 band 里的横坐标
     * @param movingLeft 悬浮球正在往左挪(旧画面留在右边)
     */
    private static int captureTrail(Robot robot, java.awt.Rectangle band, int[] base, int left, int inset,
            int ballPx, boolean movingLeft) {
        BufferedImage image = robot.createScreenCapture(band);
        int width = image.getWidth();
        int height = image.getHeight();
        if (left < 0 || left + ballPx > width) return -1;
        // 取水平中线上、圆面里左右两侧的两点认球(避开中间白色的字符和下方的小圆点)
        int quarter = (ballPx - 2 * inset) / 8;
        if (!isBallPixel(image.getRGB(left + inset + quarter, height / 2))
                && !isBallPixel(image.getRGB(left + ballPx - inset - quarter, height / 2))) {
            return -1; // 画面和窗口位置没对上(截图期间球已经挪走),这一帧不算
        }
        int x = movingLeft ? left + ballPx - inset : left + inset - 1; // 紧挨着可见的圆的后缘
        int end = movingLeft ? width : -1;
        int length = 0;
        for (; x != end; x += movingLeft ? 1 : -1) {
            int stale = 0;
            for (int y = 0; y < height; y++) {
                int rgb = image.getRGB(x, y);
                // 有拖动前的画面时,凡是和它不一样的像素都是没被重绘掉的旧画面;没有时只能按悬浮球的颜色找
                if (base.length > 0 ? differs(rgb, base[y * width + x]) : isBallPixel(rgb)) stale++;
            }
            if (stale < 2) break; // 旧画面是连着球的一整片,断开就是尽头
            length++;
        }
        return length;
    }

    /** 两个像素的颜色差得开吗(三个通道的差之和超过 30) */
    private static boolean differs(int a, int b) {
        return Math.abs(((a >> 16) & 0xFF) - ((b >> 16) & 0xFF))
                + Math.abs(((a >> 8) & 0xFF) - ((b >> 8) & 0xFF))
                + Math.abs((a & 0xFF) - (b & 0xFF)) > 30;
    }

    /**
     * 按住期间窗口位置变了多少次、每秒多少次、挪动请求最长等了多久才生效,以及最后一次请求之后过多久球才停稳。
     * 返回 {更新次数, 拖动时长, 请求最长等多久, 最后一步生效用了多久}
     */
    private static long[] profile(List<long[]> positions, long pressedAt, long lastMoveAt, List<Long> posts) {
        long updates = 0;
        long longestWait = 0;
        long lastChange = 0;
        long latestPost = 0;
        int post = 0;
        long previousX = Long.MIN_VALUE;
        long previousY = Long.MIN_VALUE;
        for (long[] sample : positions) {
            if (sample[0] < pressedAt || sample[0] > lastMoveAt + 2_000_000_000L) continue;
            while (post < posts.size() && posts.get(post) <= sample[0]) {
                latestPost = posts.get(post++);
            }
            boolean moved = sample[1] != previousX || sample[2] != previousY;
            if (!moved) continue;
            lastChange = sample[0];
            previousX = sample[1];
            previousY = sample[2];
            if (latestPost == 0 || sample[0] > lastMoveAt) continue; // 第一个请求发出前的变化(比如窗口被提到最上面)不算
            updates++;
            longestWait = Math.max(longestWait, sample[0] - latestPost);
        }
        return new long[]{updates, lastMoveAt - pressedAt, longestWait, lastChange - lastMoveAt};
    }

    private static String describe(long[] p, long[] trail) {
        String text = "窗口位置每秒更新 " + rate(p[0], p[1]) + " 次 拖动 " + (p[1] / 1_000_000) + "ms 挪动请求最长等了 "
                + (p[2] / 1_000_000) + "ms 才生效 停手后 " + Math.max(0, p[3] / 1_000_000) + "ms 追上鼠标";
        if (trail[2] > 0) {
            text += " | 屏幕画面 " + trail[2] + " 帧里拖影平均 " + Math.round((double) trail[0] / trail[2])
                    + "px 最长 " + trail[1] + "px";
        } else {
            text += " | 屏幕画面没有量到";
        }
        return text;
    }

    private static long rate(long times, long nanos) {
        return nanos <= 0 ? 0 : Math.round(times * 1_000_000_000.0 / nanos);
    }

    /**
     * 页面的绘制帧率:让页面连续请求 180 个动画帧(animate 为 true 时每帧挪动一个色块,逼它重绘),
     * 统计每秒多少帧、最长的一帧多久。只有 swt 引擎能测。
     */
    private static String pageFrameRate(Display display, boolean animate) throws InterruptedException {
        Object started = evaluate(display, "(function () { window.__faFps = null; var gaps = []; var last = 0; var n = 0;"
                + " var box = null; if (" + animate + ") { box = document.createElement('div');"
                + " box.style.cssText = 'position:fixed;left:0;top:80px;width:260px;height:160px;z-index:99999;"
                + " background:rgba(22,104,220,0.25);pointer-events:none'; document.body.appendChild(box); }"
                + " function frame(t) { if (last) gaps.push(t - last); last = t;"
                + " if (box) box.style.transform = 'translateX(' + (n * 9 % 900) + 'px)';"
                + " if (++n < 180) { requestAnimationFrame(frame); return; }"
                + " if (box) box.remove();"
                + " var body = gaps.slice(2).sort(function (a, b) { return a - b; });"
                + " window.__faFps = [body.length, Math.round(body.reduce(function (s, v) { return s + v; }, 0)),"
                + " Math.round(body[body.length - 1]), body.filter(function (g) { return g > 25; }).length]; }"
                + " requestAnimationFrame(frame); return true; })()");
        if (!Boolean.TRUE.equals(started)) {
            return "测不了(只有 swt 引擎能测)";
        }
        long deadline = System.currentTimeMillis() + 15_000;
        while (System.currentTimeMillis() < deadline) {
            Object fps = evaluate(display, "window.__faFps");
            if (fps instanceof Object[] values && values.length == 4) {
                return "每秒 " + rate((long) number(values[0]), (long) (number(values[1]) * 1_000_000))
                        + " 帧 最长一帧 " + (long) number(values[2]) + "ms 超过 25ms 的 " + (long) number(values[3]) + " 帧";
            }
            sleep(100);
        }
        return "页面没有回报(可能被节流到几乎不绘制)";
    }

    private static double number(Object value) {
        return value instanceof Number number ? number.doubleValue() : 0;
    }

    private static void drag(Robot robot, Point from, Point to) {
        if (!ownForeground("拖动")) return;
        burst(robot, () -> {
            robot.mouseMove(from.x, from.y);
            robot.mousePress(LEFT);
            for (int i = 1; i <= 12; i++) {
                robot.delay(12);
                robot.mouseMove(from.x + (to.x - from.x) * i / 12, from.y + (to.y - from.y) * i / 12);
            }
            robot.mouseRelease(LEFT);
        });
    }

    private static void click(Robot robot, Point at, int button) {
        if (!ownForeground("点击")) return;
        burst(robot, () -> {
            robot.mouseMove(at.x, at.y);
            robot.mousePress(button);
            robot.mouseRelease(button);
        });
    }

    private static void press(Robot robot, int key) {
        if (!ownForeground("按键")) return;
        burst(robot, () -> {
            robot.keyPress(key);
            robot.keyRelease(key);
        });
    }

    /**
     * 注入一组必须连在一起的动作(按下 + 松开、组合键、拖动):中间不留 Robot 的自动延时。
     * 前一个事件可能让窗口关闭、让前台换到别的程序,隔着延时发出的后续事件——尤其是"松开"——
     * 会被系统丢弃,那个键就一直被系统认为按着(之后 Esc 成了 Alt+Esc、Ctrl+A 成了 Ctrl+Alt+A)
     */
    private static void burst(Robot robot, Runnable events) {
        int delay = robot.getAutoDelay();
        robot.setAutoDelay(0);
        try {
            events.run();
        } finally {
            robot.setAutoDelay(delay);
        }
        robot.delay(delay); // 留出界面反应的时间,节奏与逐个事件时一致
    }

    /** 自动流程注入过的按键;结束时对这些键和两个鼠标键各补发一次"松开" */
    private static final int[] KEYS_INJECTED = { KeyEvent.VK_ALT, KeyEvent.VK_CONTROL, KeyEvent.VK_A, KeyEvent.VK_4,
            KeyEvent.VK_5, KeyEvent.VK_ESCAPE, KeyEvent.VK_F4 };

    /** 流程结束(或中途退出)时调用:对注入过的按键补发"松开"。没按着的键收到"松开"没有影响 */
    private static void releaseInjectedKeys(Robot robot) {
        if (robot == null) return;
        burst(robot, () -> {
            for (int key : KEYS_INJECTED) {
                robot.keyRelease(key);
            }
            robot.mouseRelease(LEFT);
            robot.mouseRelease(RIGHT);
        });
    }

    /** 模拟输入前要确认在前台的窗口;只有 --auto 的自动流程会设置 */
    private static volatile Shell inputOwner;
    private static volatile Robot autoRobot; // 自动流程用的 Robot,看门狗退出前用它把按键都松开

    /**
     * 模拟输入之前调用:确认演示窗口自己在前台,不在就把演示宿主重新激活,做不到就不发送(返回 false)。
     * 发出去的鼠标键盘事件只会交给前台程序:前台若是别的程序,模拟操作要么落进别人的窗口(Alt+F4 会关掉别人的窗口),
     * 要么被系统丢弃(前台是以管理员权限运行的程序时)。所以每组模拟输入之前都先做这个检查
     */
    private static boolean ownForeground(String what) {
        Shell shell = inputOwner;
        if (shell == null || shell.isDisposed()) return true;
        long mine = ProcessHandle.current().pid();
        long deadline = System.currentTimeMillis() + 3000;
        try {
            while (true) {
                long[] foreground = new long[1];
                shell.getDisplay().syncExec(() -> {
                    foreground[0] = OS.GetForegroundWindow();
                    if (pidOf(foreground[0]) != mine) {
                        shell.forceActive();
                    }
                });
                if (pidOf(foreground[0]) == mine) {
                    return true;
                }
                if (System.currentTimeMillis() >= deadline) break;
                Thread.sleep(100);
            }
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
        }
        step("模拟输入已跳过(" + what + "):演示窗口不在前台,前台窗口=" + windowInfo(OS.GetForegroundWindow())
                + ",本进程=" + mine);
        return false;
    }

    /** 窗口的类名和所属进程 */
    private static String windowInfo(long window) {
        return window == 0 ? "无" : className(window) + "/pid " + pidOf(window);
    }

    private static int pidOf(long window) {
        int[] pid = new int[1];
        return window == 0 || OS.GetWindowThreadProcessId(window, pid) == 0 ? 0 : pid[0];
    }

    /** 用真实鼠标点击页面里的「收起」按钮,再用悬浮球重新展开:验证鼠标事件能到达嵌入的页面 */
    private static String pageClickCollapse(Display display, Shell shell, FundAnalysisPlugin plugin, Robot robot)
            throws InterruptedException {
        org.eclipse.swt.graphics.Point[] at = new org.eclipse.swt.graphics.Point[1];
        if (!pagePoint(display, "document.querySelector('button[title=\"收起为悬浮球\"]')", at)) {
            return "找不到页面里的「收起」按钮(只有 swt 引擎能测)";
        }
        click(robot, toAwt(at[0].x, at[0].y), LEFT);
        boolean collapsed = waitFor(() -> !plugin.isExpanded(), 5000);
        Rectangle ball = geometry(display, shell).ball;
        click(robot, toAwt(ball.x + ball.width / 2, ball.y + ball.height / 2), LEFT);
        boolean reopened = waitFor(plugin::isExpanded, 5000);
        return "真实鼠标点击页面里的「收起」后已收起=" + collapsed + " 再点悬浮球重新展开=" + reopened
                + " 页面未重载=" + "kept".equals(evaluate(display, "window.__faMarker || 'lost'"));
    }

    private static final String SETTINGS_BUTTON = "Array.from(document.querySelectorAll('button')).find(function (b) {"
            + " return b.textContent.indexOf('模型设置') >= 0; }) || null";
    private static final String DRAWER = "document.querySelector('.ant-drawer')";
    private static final String DRAWER_OPEN = "!!(" + DRAWER + ") && (" + DRAWER + ").classList.contains('ant-drawer-open')";
    /** 「模型设置」抽屉里的第一个数值输入框:快进快出时间阈值 */
    private static final String NUMBER_INPUT = "document.querySelector('.ant-drawer .ant-input-number-input')";

    /**
     * 在页面里用真实鼠标键盘操作「模型设置」抽屉:打开、在数值输入框里全选后输入、按 Esc 关闭(不保存设置)。
     * 用来验证键盘输入能到达嵌入的页面、Esc 由网页自己处理、面板不会因此被关闭。
     */
    private static String pageTyping(Display display, Shell shell, Settings settings, FundAnalysisPlugin plugin,
            Robot robot, FundAnalysisPlugin.CaseInfo current) throws InterruptedException {
        org.eclipse.swt.graphics.Point[] at = new org.eclipse.swt.graphics.Point[1];
        if (!pagePoint(display, SETTINGS_BUTTON, at)) {
            return "找不到「模型设置」按钮(只有 swt 引擎能测)";
        }
        click(robot, toAwt(at[0].x, at[0].y), LEFT);
        boolean opened = waitFor(() -> Boolean.TRUE.equals(evaluate(display, DRAWER_OPEN)), 5000);
        waitForStill(display, NUMBER_INPUT, 3000); // 等抽屉的滑出动画停了再取输入框的位置
        if (!opened || !pagePoint(display, NUMBER_INPUT, at)) {
            return "「模型设置」抽屉打开=" + opened + " 取不到输入框的位置";
        }
        click(robot, toAwt(at[0].x, at[0].y), LEFT);
        boolean focused = waitFor(() -> Boolean.TRUE.equals(evaluate(display,
                "document.activeElement === " + NUMBER_INPUT)), 3000);
        sleep(150);
        String focus = focusState(display); // 键入没生效时用它定位问题
        if (!ownForeground("键入")) {
            return "输入框获得焦点=" + focused + " 键入已跳过:演示窗口不在前台 键入前 " + focus;
        }
        burst(robot, () -> {
            robot.keyPress(KeyEvent.VK_CONTROL); // 全选后输入,替换掉原来的数值
            robot.keyPress(KeyEvent.VK_A);
            robot.keyRelease(KeyEvent.VK_A);
            robot.keyRelease(KeyEvent.VK_CONTROL);
        });
        // 只用数字:中文输入法开启时也不会被当成拼音组词、选词
        String text = "45";
        for (char ch : text.toCharArray()) {
            press(robot, KeyEvent.getExtendedKeyCodeForChar(ch));
        }
        sleep(300);
        Object typed = evaluate(display, NUMBER_INPUT + ".value");
        snapshot(display, shell, settings, "3e-typing");
        press(robot, KeyEvent.VK_ESCAPE);
        boolean closed = waitFor(() -> Boolean.TRUE.equals(evaluate(display, "!(" + DRAWER_OPEN + ")")), 5000);
        boolean matched = text.equals(typed);
        String result = "输入框获得焦点=" + focused + " 键入 \"" + text + "\" 输入框读到 \"" + typed + "\" 匹配=" + matched
                + " 按 Esc 后抽屉关闭=" + closed + " 面板仍在=" + plugin.isExpanded()
                + " 仍是同一案件=" + pageShows(display, current.name());
        return matched && closed ? result : result + " 键入前 " + focus;
    }

    /** 键盘输入没生效时用来定位问题:系统前台窗口、本线程的活动窗口、焦点控件与 Win32 键盘焦点窗口、页面是否认为自己在焦点中 */
    private static String focusState(Display display) {
        Object[] own = new Object[3];
        display.syncExec(() -> {
            own[0] = display.getActiveShell();
            own[1] = display.getFocusControl();
            own[2] = windowInfo(OS.GetFocus());
        });
        return "前台窗口=" + windowInfo(OS.GetForegroundWindow()) + " 活动窗口=" + own[0] + " 焦点控件=" + own[1]
                + " 键盘焦点窗口=" + own[2] + " 本进程=" + ProcessHandle.current().pid()
                + " 页面有焦点=" + evaluate(display, "document.hasFocus()");
    }

    /** 触发一次会让页面重新加载的操作,等页面重新就绪;返回是否在限时内就绪 */
    private static boolean reload(FundAnalysisPlugin plugin, Runnable trigger) throws InterruptedException {
        CountDownLatch ready = new CountDownLatch(1);
        FundAnalysisPlugin.Listener listener = new FundAnalysisPlugin.Listener() {
            @Override
            public void onExpanded() {
                ready.countDown();
            }
        };
        plugin.addListener(listener);
        try {
            trigger.run();
            return ready.await(25, TimeUnit.SECONDS);
        } finally {
            plugin.removeListener(listener);
        }
    }

    /** 等页面上出现这段文字(案件名称、提示语等);返回是否在限时内出现。只有 swt 引擎能查页面内容 */
    private static boolean pageShows(Display display, String text) throws InterruptedException {
        return waitFor(() -> Boolean.TRUE.equals(evaluate(display,
                "(document.body ? document.body.innerText : '').includes(" + jsString(text) + ")")), 5000);
    }

    /** 页面里没有案件管理的入口(插件只负责研判,案件由宿主提供) */
    private static boolean noCaseManagement(Display display) {
        return Boolean.TRUE.equals(evaluate(display, "['新建案件', '案件管理', '进入工作台', '← 返回']"
                + ".every(function (t) { return !document.body.innerText.includes(t); })"));
    }

    /** 页面里没有上传流水文件的入口(嵌入模式下流水由主程序提供) */
    private static boolean noUploadEntry(Display display) {
        return Boolean.TRUE.equals(evaluate(display, "!document.querySelector('.ant-upload-dragger')"
                + " && !document.body.innerText.includes('数据文件')"));
    }

    /** 页面顶部的「流水 N 笔」里的 N;读不到返回 -1 */
    private static long txnCountOnPage(Display display) {
        Object count = evaluate(display, "(function () { var m = document.body.innerText.match(/流水 (\\d+) 笔/);"
                + " return m ? Number(m[1]) : -1; })()");
        return count instanceof Number number ? number.longValue() : -1;
    }

    /**
     * 切到页面的「人员档案」,等它加载完,返回列出的人数;读不到返回 -1。看完切回「案件总览」。
     * 页面正在重新加载的那一会儿读不到,调用方按需要重试
     */
    private static long personsOnPage(Display display) {
        try {
            if (!waitForTab(display, "人员档案", 8000)) return -1;
            Object count = settledOnPersonsTab(display, "tab.querySelectorAll('.person-card').length");
            return count instanceof Number number ? number.longValue() : -1;
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            return -1;
        } finally {
            openTab(display, "案件总览");
        }
    }

    /** 切到「人员档案」页,等它加载完,看页面上有没有这段文字(例如主程序还没交人员时的提示);看完切回「案件总览」 */
    private static boolean personsTabShows(Display display, String text) {
        try {
            if (!waitForTab(display, "人员档案", 8000)) return false;
            return Boolean.TRUE.equals(settledOnPersonsTab(display, "tab.innerText.includes(" + jsString(text) + ")"));
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            return false;
        } finally {
            openTab(display, "案件总览");
        }
    }

    /**
     * 等「人员档案」加载完再读一个值:连着两次(间隔 150ms)读数相同、且都不在加载中,才算数;读不到返回 null。
     * 刚点开的那一瞬间数据还没取回来,这时卡片数是 0、还会先显示"没有人员"的提示,都不能当真
     */
    private static Object settledOnPersonsTab(Display display, String expression) throws InterruptedException {
        String script = "(function () { var tab = document.querySelector('.people-tab'); if (!tab) return null;"
                + " return [!!tab.querySelector('.ant-spin-spinning'), " + expression + "]; })()";
        String previous = null;
        long deadline = System.currentTimeMillis() + 8000;
        while (System.currentTimeMillis() < deadline) {
            sleep(150);
            Object state = evaluate(display, script);
            if (state instanceof Object[] values && values.length == 2 && !Boolean.TRUE.equals(values[0])) {
                String current = String.valueOf(values[1]);
                if (current.equals(previous)) return values[1];
                previous = current;
            } else {
                previous = null;
            }
        }
        return null;
    }

    /** 等页面上出现那一排页签,再点其中一个;限时内点不到返回 false(页面正在重新加载时会这样) */
    private static boolean waitForTab(Display display, String label, long timeoutMillis) throws InterruptedException {
        long deadline = System.currentTimeMillis() + timeoutMillis;
        while (System.currentTimeMillis() < deadline) {
            if (openTab(display, label)) return true;
            sleep(150);
        }
        return false;
    }

    /** 点页面右侧那一排页签里文字相同的一个;页面上找不到返回 false */
    private static boolean openTab(Display display, String label) {
        return Boolean.TRUE.equals(evaluate(display, "(function () { var tab = Array.prototype.filter.call("
                + "document.querySelectorAll('.hnav-item'), function (e) { return e.innerText.trim() === " + jsString(label) + "; })[0];"
                + " if (!tab) return false; tab.click(); return true; })()"));
    }

    /** 等流水入库完成,返回总笔数;没有返回值的(清空)返回"是";失败或超时返回说明文字 */
    private static String settled(CompletableFuture<?> data, int timeoutSeconds) throws InterruptedException {
        try {
            Object outcome = data.get(timeoutSeconds, TimeUnit.SECONDS);
            return outcome == null ? "是" : String.valueOf(outcome);
        } catch (ExecutionException | TimeoutException e) {
            Throwable cause = e instanceof ExecutionException && e.getCause() != null ? e.getCause() : e;
            return "失败(" + cause + ")";
        }
    }

    /** 交一批应当被拒绝的流水,描述 Future 的结局:期望是 ImportException,并带上失败前已入库的笔数 */
    private static String rejectedImport(FundAnalysisPlugin plugin, String caseId,
            List<FundAnalysisPlugin.TransactionInfo> rows) throws InterruptedException {
        try {
            plugin.setTransactions(caseId, rows).get(90, TimeUnit.SECONDS);
            return "没有被拒绝(结果是一串笔数)";
        } catch (ExecutionException e) {
            if (e.getCause() instanceof FundAnalysisPlugin.ImportException failure) {
                return "Future 以 ImportException 结束(已入库 " + failure.accepted() + " 笔): " + failure.getMessage();
            }
            return "以其他异常结束(" + e.getCause() + ")";
        } catch (TimeoutException e) {
            return "90 秒没有结果";
        }
    }

    private static String jsString(String text) {
        return "'" + text.replace("\\", "\\\\").replace("'", "\\'") + "'";
    }

    /** 等页面元素的位置连续几次取样都不变(例如弹出动画结束) */
    private static boolean waitForStill(Display display, String elementJs, long timeoutMillis)
            throws InterruptedException {
        long deadline = System.currentTimeMillis() + timeoutMillis;
        String previous = null;
        int same = 0;
        while (same < 3 && System.currentTimeMillis() < deadline) {
            Object rect = evaluate(display, "(function () { var e = " + elementJs
                    + "; if (!e || !e.getBoundingClientRect) return null; var r = e.getBoundingClientRect();"
                    + " return [Math.round(r.left), Math.round(r.top), Math.round(r.width), Math.round(r.height)]; })()");
            String current = rect instanceof Object[] values ? Arrays.toString(values) : String.valueOf(rect);
            same = current.equals(previous) ? same + 1 : 0;
            previous = current;
            sleep(120);
        }
        return same >= 3;
    }

    /** 页面元素中心点在屏幕上的位置(物理像素);不是 swt 引擎或找不到元素时返回 false */
    private static boolean pagePoint(Display display, String elementJs, org.eclipse.swt.graphics.Point[] out) {
        display.syncExec(() -> {
            SwtBrowserPage page = SwtBrowserPage.current;
            out[0] = page == null ? null : page.elementCenter(elementJs);
        });
        return out[0] != null;
    }

    /**
     * 以功能面板的窗口为父窗口弹出 SWT 对话框(JxBrowser 自带的默认对话框就是这样弹的),
     * 检查它是否出现在最前、与宿主窗口的关系是否正常,然后按 Esc 关闭。
     */
    private static String dialogs(Display display, Shell shell, Settings settings, Robot robot) throws InterruptedException {
        return "文件对话框{" + dialog(display, shell, settings, robot, "3b-file-dialog", () -> {
            FileDialog picker = new FileDialog(overlay(shell, false), SWT.OPEN | SWT.MULTI);
            picker.setText("嵌入验证:选择文件");
            picker.open();
        }) + "} 消息框{" + dialog(display, shell, settings, robot, "3b-message-box", () -> {
            MessageBox box = new MessageBox(overlay(shell, false), SWT.OK | SWT.ICON_INFORMATION);
            box.setText("嵌入验证");
            box.setMessage("以功能面板的窗口为父窗口弹出的消息框");
            box.open();
        }) + "}";
    }

    private static String dialog(Display display, Shell shell, Settings settings, Robot robot, String shot, Runnable open)
            throws InterruptedException {
        long[] hostHandle = new long[1];
        long[] panelHandle = new long[1];
        long[][] overlays = new long[1][]; // 悬浮圆、面板:独立窗口模式下它们也是宿主的弹出窗口
        Rectangle[] area = new Rectangle[1];
        Throwable[] failure = new Throwable[1];
        Shell[] panel = new Shell[1];
        display.syncExec(() -> {
            hostHandle[0] = shell.handle;
            panel[0] = overlay(shell, false);
            panelHandle[0] = panel[0] == null ? 0 : panel[0].handle;
            overlays[0] = Arrays.stream(shell.getShells()).mapToLong(child -> child.handle).toArray();
            area[0] = shell.getBounds();
        });
        if (panel[0] == null) {
            return "功能面板窗口不存在";
        }
        // 以面板窗口为父窗口打开;模态对话框会占住界面线程,所以放到界面线程的队列里
        display.asyncExec(() -> {
            try {
                open.run();
            } catch (RuntimeException | Error e) {
                failure[0] = e;
            }
        });
        long popup = waitForDialog(hostHandle[0], overlays[0], 5000);
        if (popup == 0) {
            // 没等到对话框;万一界面线程正停在对话框里,按 Esc 解围
            press(robot, KeyEvent.VK_ESCAPE);
            return "未检测到对话框" + (failure[0] == null ? "" : " 打开失败: " + failure[0]);
        }
        boolean foreground = OS.GetForegroundWindow() == popup;
        long owner = OS.GetWindow(popup, OS.GW_OWNER);
        String ownerText = owner == hostHandle[0] ? "宿主窗口" : owner == panelHandle[0] ? "面板窗口" : "0x" + Long.toHexString(owner);
        sleep(400); // 等对话框画完再截图
        snapshotArea(area[0], "宿主=" + area[0], settings, shot);
        boolean inFront = OS.GetForegroundWindow() == popup;
        if (!inFront) {
            // 前台被别的程序拿走了。对话框本来就该在前台,试着把它要回来
            String elsewhere = windowInfo(OS.GetForegroundWindow());
            display.syncExec(() -> OS.SetForegroundWindow(popup));
            inFront = waitFor(() -> OS.GetForegroundWindow() == popup, 2000);
            ownerText += inFront ? "" : " 按键前前台在别处(" + elsewhere + ")";
        }
        press(robot, KeyEvent.VK_ESCAPE);
        // 关闭后键盘焦点回到宿主窗口;独立窗口模式下面板自己就是顶层窗口,焦点回到面板
        boolean closed = waitFor(() -> {
            long active = OS.GetForegroundWindow();
            return active == hostHandle[0] || active == panelHandle[0] || !OS.IsWindowVisible(popup);
        }, 5000);
        String result = "已弹出 所属=" + ownerText + " 位于最前=" + foreground + " 按键前仍在前台=" + inFront
                + " Esc 后关闭并回到宿主=" + closed;
        if (OS.IsWindowVisible(popup)) {
            // 没被 Esc 关掉(按键没送达)。对话框占着界面线程,后面的流程会卡死,这里代为关闭
            OS.PostMessage(popup, OS.WM_CLOSE, 0, 0);
            result += "(Esc 未生效,已代为关闭=" + waitFor(() -> !OS.IsWindowVisible(popup), 5000) + ")";
        }
        return result;
    }

    /**
     * 等待宿主之上出现对话框窗口;对话框在前台,或是宿主的弹出窗口。
     * overlays 是插件自己的叠放窗口:独立窗口模式下它们也是 owned 弹出窗口、同样是对话框窗口类,不能当成对话框
     */
    private static long waitForDialog(long hostHandle, long[] overlays, long timeoutMillis) throws InterruptedException {
        long deadline = System.currentTimeMillis() + timeoutMillis;
        while (System.currentTimeMillis() < deadline) {
            long foreground = OS.GetForegroundWindow();
            if (foreground != 0 && foreground != hostHandle && DIALOG_CLASS.equals(className(foreground))
                    && Arrays.stream(overlays).noneMatch(overlay -> overlay == foreground)) {
                return foreground;
            }
            long popup = OS.GetLastActivePopup(hostHandle);
            if (popup != 0 && popup != hostHandle && OS.IsWindowVisible(popup)
                    && Arrays.stream(overlays).noneMatch(overlay -> overlay == popup)) {
                return popup;
            }
            sleep(50);
        }
        return 0;
    }

    private static boolean waitFor(BooleanSupplier condition, long timeoutMillis) throws InterruptedException {
        long deadline = System.currentTimeMillis() + timeoutMillis;
        while (System.currentTimeMillis() < deadline) {
            if (condition.getAsBoolean()) return true;
            sleep(50);
        }
        return condition.getAsBoolean();
    }

    // ---------- 页面脚本 ----------

    /** 在当前页面里执行脚本并返回结果(内部切到 UI 线程);只有 swt 引擎支持,否则返回 null */
    private static Object evaluate(Display display, String script) {
        Object[] result = new Object[1];
        display.syncExec(() -> {
            SwtBrowserPage page = SwtBrowserPage.current;
            result[0] = page == null ? null : page.evaluate(script);
        });
        return result[0];
    }

    /** 只执行、不取结果(内部切到 UI 线程) */
    private static void runScript(Display display, String script) {
        display.syncExec(() -> {
            SwtBrowserPage page = SwtBrowserPage.current;
            if (page != null) {
                page.run(script);
            }
        });
    }

    // ---------- 后端 ----------

    private static boolean waitPortClosed(String baseUrl, int timeoutSeconds) {
        if (baseUrl == null) return true;
        long deadline = System.currentTimeMillis() + timeoutSeconds * 1000L;
        while (System.currentTimeMillis() < deadline) {
            HttpURLConnection connection = null;
            try {
                connection = (HttpURLConnection) URI.create(baseUrl + "/api/settings").toURL().openConnection();
                connection.setConnectTimeout(500);
                connection.setReadTimeout(500);
                connection.getResponseCode();
            } catch (IOException e) {
                return true; // 连接被拒绝 = 后端已退出
            } finally {
                if (connection != null) {
                    connection.disconnect();
                }
            }
            try {
                Thread.sleep(200);
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
                return false;
            }
        }
        return false;
    }

    /** 强制结束从数据目录启动的后端进程,模拟后端崩溃;返回是否找到了进程 */
    private static boolean killBackend(Path home) {
        if (home == null) return false;
        return backendProcesses(home).findFirst().map(ProcessHandle::destroyForcibly).orElse(false);
    }

    /** 是否还有从数据目录启动的后端进程(插件释放后应为 false) */
    private static boolean backendProcessAlive(Path home) {
        return backendProcesses(home).anyMatch(ProcessHandle::isAlive);
    }

    private static java.util.stream.Stream<ProcessHandle> backendProcesses(Path home) {
        String prefix = home.toAbsolutePath().toString().replace('\\', '/');
        return ProcessHandle.allProcesses().filter(process -> process.info().command()
                .map(command -> command.replace('\\', '/').startsWith(prefix)).orElse(false));
    }

    // ---------- 截图 ----------

    /** 只截取本程序窗口(宿主窗口 + 其子窗口)覆盖的区域,按显示器物理分辨率输出 */
    private static void snapshot(Display display, Shell shell, Settings settings, String name) {
        if (settings.shots == null) return;
        Rectangle[] area = new Rectangle[1];
        StringBuilder[] windows = new StringBuilder[1];
        display.syncExec(() -> {
            area[0] = shell.getBounds();
            windows[0] = new StringBuilder("宿主=").append(area[0]);
            for (Shell child : shell.getShells()) {
                if (!child.isDisposed() && child.isVisible()) {
                    Rectangle bounds = child.getBounds();
                    area[0] = area[0].union(bounds);
                    windows[0].append(" 子窗口=").append(bounds);
                }
            }
        });
        snapshotArea(area[0], windows[0].toString(), settings, name);
    }

    private static void snapshotArea(Rectangle area, String windows, Settings settings, String name) {
        if (settings.shots == null) return;
        try {
            Files.createDirectories(settings.shots);
            // SWT 坐标是物理像素,AWT 截图接口用逻辑坐标,需要除以显示缩放(演示窗口在主显示器上)
            double scale = awtScale();
            java.awt.Rectangle logical = new java.awt.Rectangle(
                    (int) Math.floor(area.x / scale), (int) Math.floor(area.y / scale),
                    (int) Math.ceil(area.width / scale), (int) Math.ceil(area.height / scale));
            // 只截主显示器范围内的部分:窗口被移到屏幕外(例如最小化的 -32000)时外包矩形会非常大
            java.awt.Rectangle screen = new java.awt.Rectangle(Toolkit.getDefaultToolkit().getScreenSize());
            logical = logical.intersection(screen);
            if (logical.isEmpty()) {
                step("截图 " + name + " 跳过:窗口不在屏幕上 区域=" + area + " " + windows);
                return;
            }
            MultiResolutionImage capture = new Robot().createMultiResolutionScreenCapture(logical);
            BufferedImage image = (BufferedImage) capture.getResolutionVariants().stream()
                    .max(Comparator.comparingDouble(value -> value.getWidth(null))).orElseThrow();
            Path file = settings.shots.resolve(name + ".png");
            ImageIO.write(image, "png", file.toFile());
            step("截图 " + file + " 区域=" + area + " 尺寸=" + image.getWidth() + "x" + image.getHeight() + " " + windows);
        } catch (Exception e) {
            step("截图失败: " + e);
        }
    }

    private static void step(String message) {
        System.out.println("[demo] " + message);
        System.out.flush();
    }

    /** 某个线程当前的调用栈(取前几帧),自动流程卡死时用来定位 */
    private static String stackOf(String threadName) {
        for (Map.Entry<Thread, StackTraceElement[]> entry : Thread.getAllStackTraces().entrySet()) {
            if (!entry.getKey().getName().equals(threadName)) continue;
            StringBuilder text = new StringBuilder();
            int shown = 0;
            for (StackTraceElement frame : entry.getValue()) {
                if (shown == 12 || text.length() > 400) break;
                if (shown++ > 0) text.append("\n        at ");
                text.append(frame);
            }
            return text.toString();
        }
        return "(未找到)";
    }

    private static void sleep(long millis) throws InterruptedException {
        Thread.sleep(millis);
    }

    // ---------- 参数 ----------

    private enum Engine { JXBROWSER, SWT }

    private static final class Settings {
        Path home;
        Engine engine = Engine.JXBROWSER;
        boolean floating;   // 不嵌入宿主窗口,用贴着宿主移动的独立窗口
        boolean auto;
        boolean check;
        boolean drag;      // 只量悬浮球的拖动流畅度和页面的绘制帧率
        boolean heavyHost; // 宿主的内容区每重绘一次要 20 毫秒(模拟大画布一类的重型内容)
        boolean plainBall; // 悬浮圆用普通子窗口,不设分层(对照用)
        Path shots;

        static Settings parse(String[] args) {
            Settings settings = new Settings();
            for (int i = 0; i < args.length; i++) {
                int[] cursor = {i};
                String home = value(args, cursor, "--home");
                String shots = value(args, cursor, "--shots");
                String engine = value(args, cursor, "--engine");
                if (home != null) {
                    settings.home = Path.of(home);
                } else if (shots != null) {
                    settings.shots = Path.of(shots);
                } else if ("swt".equals(engine)) {
                    settings.engine = Engine.SWT;
                } else if ("jxbrowser".equals(engine)) {
                    settings.engine = Engine.JXBROWSER;
                } else if ("--auto".equals(args[i])) {
                    settings.auto = true;
                } else if ("--check".equals(args[i])) {
                    settings.check = true;
                } else if ("--floating".equals(args[i])) {
                    settings.floating = true;
                } else if ("--drag".equals(args[i])) {
                    settings.drag = true;
                } else if ("--heavy-host".equals(args[i])) {
                    settings.heavyHost = true;
                } else if ("--plain-ball".equals(args[i])) {
                    settings.plainBall = true;
                } else {
                    throw new IllegalArgumentException("未知参数: " + args[i]
                            + "(支持 --home=<目录> --engine=swt|jxbrowser --auto --check --drag --floating"
                            + " --heavy-host --plain-ball --shots=<目录>)");
                }
                i = cursor[0];
            }
            return settings;
        }

        /** 取出选项值:兼容 {@code --name=value} 与 {@code --name value} 两种写法;不是该选项返回 null */
        private static String value(String[] args, int[] cursor, String name) {
            String arg = args[cursor[0]];
            if (!arg.equals(name) && !arg.startsWith(name + "=")) {
                return null;
            }
            if (arg.length() > name.length()) {
                return arg.substring(name.length() + 1);
            }
            if (++cursor[0] >= args.length) {
                throw new IllegalArgumentException(name + " 缺少参数值");
            }
            return args[cursor[0]];
        }
    }
}
