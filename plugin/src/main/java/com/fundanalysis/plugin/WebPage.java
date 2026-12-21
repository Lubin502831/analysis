package com.fundanalysis.plugin;

import org.eclipse.swt.widgets.Composite;
import org.eclipse.swt.widgets.Control;

/**
 * 功能页面的浏览器实现。默认是 JxBrowser({@code JxBrowserPage});
 * 没有许可密钥的环境或测试时可通过 {@link PluginOptions.Builder#pageFactory} 替换。
 *
 * <p>生命周期:{@link #prepare()}(后台线程)→ {@link #createControl}(UI 线程)→ {@link #load}
 * → {@link #dispose}。
 */
public interface WebPage {

    /** 后台线程调用:准备引擎等耗时资源,失败抛异常 */
    void prepare() throws Exception;

    /** SWT UI 线程调用:创建页面控件 */
    Control createControl(Composite parent);

    /**
     * 把宿主交给插件的案件交给页面(JSON 字符串,格式见 {@link FundJsBridge#hostCase()},没有案件时为 null)。
     * 页面启动时经桥接读取;在 {@link #load} 之前调用。
     */
    void setCase(String json);

    /** 导航到功能页 */
    void load(String url);

    /** 页面已不可用(崩溃/关闭),需要重建 */
    boolean isDead();

    /** 释放资源 */
    void dispose();
}
