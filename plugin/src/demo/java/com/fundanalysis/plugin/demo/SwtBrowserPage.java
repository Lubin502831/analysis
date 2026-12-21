package com.fundanalysis.plugin.demo;

import com.fundanalysis.plugin.PluginOptions;
import com.fundanalysis.plugin.WebPage;
import org.eclipse.swt.SWT;
import org.eclipse.swt.SWTError;
import org.eclipse.swt.browser.Browser;
import org.eclipse.swt.browser.BrowserFunction;
import org.eclipse.swt.browser.ProgressAdapter;
import org.eclipse.swt.browser.ProgressEvent;
import org.eclipse.swt.widgets.Composite;
import org.eclipse.swt.widgets.Control;
import org.eclipse.swt.widgets.Display;

/**
 * 用 SWT 自带浏览器(WebView2)承载功能页面的替身实现,仅演示宿主使用。
 *
 * <p>没有 JxBrowser 许可时也能体验完整的悬浮球 ⇄ 功能页面流程;
 * 真实插件使用的是 {@code JxBrowserPage}。接口约定与真实实现一致:
 * 页面通过 {@code window.fundBridge.collapse()} / {@code appReady()} 调用宿主。
 */
final class SwtBrowserPage implements WebPage {

    private static final String INJECT_SCRIPT = """
            (function () {
              window.fundBridge = {
                collapse: function () { window.__fundCollapse(); },
                appReady: function () { window.__fundReady(); },
                hostCase: function () { return window.__fundCase(); }
              };
              window.dispatchEvent(new CustomEvent('fund:bridge'));
            })();
            """;

    /** 最近创建的页面,供自动化验证向页面注入脚本 */
    static volatile SwtBrowserPage current;

    private final Runnable onCollapse;
    private final Runnable onReady;
    /** 宿主交给插件的案件(JSON 字符串);null 表示没有案件 */
    private volatile String caseJson;
    private Browser browser;
    private BrowserFunction collapseFunction;
    private BrowserFunction readyFunction;
    private BrowserFunction caseFunction;
    private BrowserFunction probeFunction;
    private volatile boolean probePending;
    private Object probeResult;

    SwtBrowserPage(Display display, PluginOptions options, Runnable onCollapse, Runnable onReady, Runnable onDead) {
        this.onCollapse = onCollapse;
        this.onReady = onReady;
    }

    @Override
    public void prepare() {
        // SWT Browser 只能在 UI 线程创建,没有需要提前准备的后台资源
    }

    @Override
    public Control createControl(Composite parent) {
        try {
            browser = new Browser(parent, SWT.EDGE);
        } catch (SWTError e) {
            browser = new Browser(parent, SWT.NONE);
        }
        collapseFunction = new BrowserFunction(browser, "__fundCollapse") {
            @Override
            public Object function(Object[] arguments) {
                onCollapse.run();
                return null;
            }
        };
        readyFunction = new BrowserFunction(browser, "__fundReady") {
            @Override
            public Object function(Object[] arguments) {
                onReady.run();
                return null;
            }
        };
        // 页面启动时向插件要宿主提供的案件:返回 JSON 字符串或 null
        caseFunction = new BrowserFunction(browser, "__fundCase") {
            @Override
            public Object function(Object[] arguments) {
                return caseJson;
            }
        };
        // 取脚本返回值用:Browser.execute 是异步的,结果经这个回调带回并唤醒等待方
        probeFunction = new BrowserFunction(browser, "__fundProbe") {
            @Override
            public Object function(Object[] arguments) {
                probeResult = arguments.length > 0 ? arguments[0] : null;
                probePending = false;
                return null;
            }
        };
        browser.addProgressListener(new ProgressAdapter() {
            @Override
            public void completed(ProgressEvent event) {
                // SWT 没有"文档加载前"的注入时机,只能加载完成后补注入并通知页面
                browser.execute(INJECT_SCRIPT);
            }
        });
        current = this;
        return browser;
    }

    @Override
    public void setCase(String json) {
        caseJson = json;
    }

    @Override
    public void load(String url) {
        browser.setUrl(url);
    }

    @Override
    public boolean isDead() {
        return browser == null || browser.isDisposed();
    }

    @Override
    public void dispose() {
        if (browser != null && !browser.isDisposed()) {
            browser.dispose();
        }
    }

    /**
     * 在页面中执行表达式并返回结果(UI 线程调用)。
     * SWT 的 Browser.execute 是异步的,这里用回调把结果带回来,并在 UI 线程上转动事件循环等待,最多 3 秒。
     */
    Object evaluate(String script) {
        if (browser == null || browser.isDisposed()) {
            return null;
        }
        Display display = browser.getDisplay();
        probeResult = null;
        probePending = true;
        browser.execute("window.__fundProbe((function () { return (" + script + "); })())");
        long deadline = System.currentTimeMillis() + 3_000;
        while (probePending && System.currentTimeMillis() < deadline) {
            if (!display.readAndDispatch()) {
                display.sleep();
            }
        }
        return probeResult;
    }

    /** 只执行、不取结果,也不等待(UI 线程调用);用于会让页面窗口隐藏的脚本 */
    void run(String script) {
        if (browser != null && !browser.isDisposed()) {
            browser.execute(script);
        }
    }

    /**
     * 页面里某个元素的中心点在屏幕上的位置(物理像素),UI 线程调用。
     *
     * @param elementJs 求值为页面元素的 JS 表达式,例如 {@code "document.querySelector('#ok')"}
     * @return 表达式求值不是元素时返回 null
     */
    org.eclipse.swt.graphics.Point elementCenter(String elementJs) {
        if (browser == null || browser.isDisposed()) return null;
        Object center = evaluate("(function () { var e = " + elementJs + "; if (!e || !e.getBoundingClientRect) return null;"
                + " var r = e.getBoundingClientRect();"
                + " return [r.left + r.width / 2, r.top + r.height / 2, window.devicePixelRatio]; })()");
        if (!(center instanceof Object[] values) || values.length < 3
                || !(values[0] instanceof Number x) || !(values[1] instanceof Number y)
                || !(values[2] instanceof Number ratio)) {
            return null;
        }
        // 页面坐标是 CSS 像素,屏幕坐标是物理像素
        return browser.toDisplay((int) Math.round(x.doubleValue() * ratio.doubleValue()),
                (int) Math.round(y.doubleValue() * ratio.doubleValue()));
    }
}
