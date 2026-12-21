package com.fundanalysis.plugin;

import com.teamdev.jxbrowser.js.JsAccessible;
import org.eclipse.swt.widgets.Display;

/**
 * 注入到页面的 Java 对象,页面通过 {@code window.fundBridge} 调用。
 * 由 JxBrowser 在页面脚本执行前注入(InjectJsCallback),所以页面首帧即可用。
 */
public final class FundJsBridge {

    private final Display display;
    private final Runnable onCollapse;
    private final Runnable onAppReady;
    /** 宿主当前交给插件的案件(JSON 字符串);null 表示没有案件 */
    private volatile String caseJson;

    FundJsBridge(Display display, Runnable onCollapse, Runnable onAppReady) {
        this.display = display;
        this.onCollapse = onCollapse;
        this.onAppReady = onAppReady;
    }

    /** {@code window.fundBridge.collapse()}:收起为悬浮球 */
    @JsAccessible
    public void collapse() {
        Ui.async(display, onCollapse);
    }

    /** {@code window.fundBridge.appReady()}:页面已挂载,可以撤掉加载遮罩 */
    @JsAccessible
    public void appReady() {
        Ui.async(display, onAppReady);
    }

    /**
     * {@code window.fundBridge.hostCase()}:宿主交给插件的案件,
     * JSON 字符串 {@code {"id","name","number","note"}};没有则返回 null
     */
    @JsAccessible
    public String hostCase() {
        return caseJson;
    }

    /** 更新宿主交给插件的案件(JSON 字符串);null 表示没有案件 */
    void setCase(String json) {
        caseJson = json;
    }
}
