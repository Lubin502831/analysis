package com.fundanalysis.plugin;

import com.teamdev.jxbrowser.browser.Browser;
import com.teamdev.jxbrowser.browser.callback.InjectJsCallback;
import com.teamdev.jxbrowser.engine.Engine;
import com.teamdev.jxbrowser.engine.EngineOptions;
import com.teamdev.jxbrowser.engine.Language;
import com.teamdev.jxbrowser.engine.RenderingMode;
import com.teamdev.jxbrowser.engine.event.EngineCrashed;
import com.teamdev.jxbrowser.event.Subscription;
import com.teamdev.jxbrowser.frame.Frame;
import com.teamdev.jxbrowser.js.JsObject;
import com.teamdev.jxbrowser.view.swt.BrowserView;
import org.eclipse.swt.widgets.Composite;
import org.eclipse.swt.widgets.Control;
import org.eclipse.swt.widgets.Display;
import java.nio.file.Files;
import java.nio.file.Path;

/**
 * 基于 JxBrowser 的功能页面。
 *
 * <p>宿主提供了 Engine 时复用它(共享 Chromium 进程与宿主许可);否则自建引擎,
 * 使用数据目录下独立的用户数据目录,避免与宿主引擎冲突。
 */
final class JxBrowserPage implements WebPage {

    static final String BRIDGE_NAME = "fundBridge";

    private final PluginOptions options;
    private final FundJsBridge bridge;
    private final Runnable onDead;

    private Engine engine;
    private Browser browser;
    private Subscription crashSubscription;
    private boolean ownEngine;

    JxBrowserPage(Display display, PluginOptions options, Runnable onCollapse, Runnable onReady, Runnable onDead) {
        this.options = options;
        this.onDead = onDead;
        this.bridge = new FundJsBridge(display, onCollapse, onReady);
    }

    @Override
    public void prepare() throws Exception {
        try {
            Engine shared = options.engine();
            if (shared != null) {
                if (shared.isClosed()) {
                    throw new IllegalStateException("宿主提供的浏览器引擎已关闭");
                }
                engine = shared;
            } else {
                EngineOptions.Builder builder = EngineOptions.newBuilder(RenderingMode.HARDWARE_ACCELERATED)
                        .language(Language.CHINESE);
                String license = options.licenseKey();
                if (license != null && !license.isBlank()) {
                    builder.licenseKey(license);
                }
                Path profile = options.userDataDir();
                Files.createDirectories(profile);
                builder.userDataDir(profile);
                if (options.chromiumDir() != null) {
                    builder.chromiumDir(options.chromiumDir());
                }
                engine = Engine.newInstance(builder.build());
                ownEngine = true;
            }
            browser = engine.newBrowser();
            browser.settings().defaultEncoding("UTF-8");
            // 与宿主做法一致:页面脚本执行前把 Java 对象挂到 window 上
            browser.set(InjectJsCallback.class, params -> {
                inject(params.frame());
                return InjectJsCallback.Response.proceed();
            });
            crashSubscription = engine.on(EngineCrashed.class, event -> onDead.run());
        } catch (RuntimeException | Error e) {
            release();
            throw e;
        }
    }

    private void inject(Frame frame) {
        try {
            if (frame == null) {
                return;
            }
            Object window = frame.executeJavaScript("window");
            if (window instanceof JsObject jsObject) {
                jsObject.putProperty(BRIDGE_NAME, bridge);
            }
        } catch (RuntimeException e) {
            PluginLog.warn("注入页面桥接对象失败: %s", e.toString());
        }
    }

    @Override
    public Control createControl(Composite parent) {
        return BrowserView.newInstance(parent, browser);
    }

    @Override
    public void setCase(String json) {
        bridge.setCase(json);
    }

    @Override
    public void load(String url) {
        browser.navigation().loadUrl(url);
    }

    @Override
    public boolean isDead() {
        return browser == null || browser.isClosed() || engine == null || engine.isClosed();
    }

    @Override
    public void dispose() {
        Subscription subscription = crashSubscription;
        crashSubscription = null;
        if (subscription != null) {
            subscription.unsubscribe();
        }
        release();
    }

    /** 只关闭自建的引擎;宿主共享的引擎留给宿主管理 */
    private void release() {
        Browser closingBrowser = browser;
        Engine closingEngine = engine;
        browser = null;
        engine = null;
        boolean closeEngine = ownEngine;
        ownEngine = false;
        try {
            if (closingBrowser != null && !closingBrowser.isClosed()) {
                closingBrowser.close();
            }
        } catch (RuntimeException e) {
            PluginLog.warn("关闭浏览器页面失败: %s", e.toString());
        }
        if (closeEngine && closingEngine != null && !closingEngine.isClosed()) {
            try {
                closingEngine.close();
            } catch (RuntimeException e) {
                PluginLog.warn("关闭浏览器引擎失败: %s", e.toString());
            }
        }
    }
}
