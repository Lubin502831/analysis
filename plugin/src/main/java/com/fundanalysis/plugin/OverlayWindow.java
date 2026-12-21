package com.fundanalysis.plugin;

import org.eclipse.swt.SWT;
import org.eclipse.swt.graphics.Point;
import org.eclipse.swt.graphics.Rectangle;
import org.eclipse.swt.graphics.Region;
import org.eclipse.swt.widgets.Shell;

/**
 * 盖在宿主内容之上的无边框窗口,悬浮圆和功能面板都用它。
 *
 * <p>窗口按宿主 Shell 的 owned 窗口创建,随即改成宿主窗口内部的子窗口:先在宿主客户区里建一个
 * SWT 不知道的父窗口(见 {@link Win32#createCarrier}),再把它挂到那个窗口下。
 * 从此它就在宿主窗口内部:随宿主移动、被宿主的边界裁剪、和宿主一起被截屏;
 * 而宿主的布局器找不到它,既不会给它留位置,也不会挪动它。
 * 做不成子窗口时(非 Windows,或系统拒绝)它仍是 owned 窗口,
 * 由 {@link OverlayLayer} 让它贴着宿主移动,外部表现一致。
 *
 * <p>位置一律用相对宿主客户区的坐标(物理像素)。
 */
final class OverlayWindow {

    private final OverlayLayer layer;
    private final Shell host;
    final Shell shell;
    /** 嵌入成功时:宿主客户区里那个不属于 SWT 的父窗口(本窗口挂在它下面);否则为 0 */
    private long carrier;
    private Rectangle bounds = new Rectangle(0, 0, 0, 0);
    private Region region;
    private Runnable onHostResize;
    private Runnable onCloseRequested;
    private boolean shown;
    private boolean tracksDisplayChange;
    private boolean disposed;
    /** 垫片窗口是分层窗口(见 Win32.composite):显示出来之后要显式重画一遍,否则内容是空的 */
    private boolean composited;
    /** 铺满垫片窗口的那个窗口上一次摆好的大小;相同时拖动途中不再重复摆放 */
    private int filledWidth = -1;
    private int filledHeight = -1;

    /**
     * @param floats 会被频繁拖动的窗口传 true:嵌入后把它的垫片窗口设成分层窗口,拖动时不会迫使底下的宿主内容重绘
     *               (见 {@link Win32#composite});窗口里不能放浏览器这类带硬件加速子窗口的控件
     */
    OverlayWindow(OverlayLayer layer, Shell host, int style, boolean embed, boolean floats) {
        this.layer = layer;
        this.host = host;
        this.shell = new Shell(host, style);
        this.carrier = adopt(shell, host, embed);
        // 只把垫片窗口设成分层窗口,拖动时挪的是它;里面的窗口保持普通窗口才能正常绘制
        // (也设成分层的话,它的绘制到不了屏幕上,整个是一块黑)
        this.composited = carrier != 0 && floats && Win32.composite(carrier);
        if (carrier != 0 && floats && !composited) {
            PluginLog.info("系统不支持把嵌入的悬浮圆设成分层窗口,沿用普通子窗口");
        }
        // 叠放窗口只随插件释放。SWT 的默认行为会请求关闭它:页面里的 Esc 被当成"关闭对话框",
        // 走到 Shell.traverseEscape → close()。这里一律拒绝,窗口绝不会因此被销毁
        shell.addListener(SWT.Close, event -> {
            event.doit = false;
            if (!disposed && onCloseRequested != null) {
                onCloseRequested.run();
            }
        });
        // 窗口被别人销毁时(例如宿主释放时系统连带销毁子窗口)同步注销,避免叠放层再去操作它
        shell.addListener(SWT.Dispose, event -> {
            disposed = true;
            layer.unregister(this);
        });
        layer.register(this);
    }

    private static long adopt(Shell window, Shell host, boolean embed) {
        if (!embed) return 0;
        if (!Win32.AVAILABLE) {
            PluginLog.info("当前 SWT 不带嵌入所需的内部接口(只有 Windows 版 SWT 支持),使用跟随宿主的独立窗口");
            return 0;
        }
        try {
            long carrier = Win32.createCarrier(host.handle);
            if (carrier != 0 && Win32.embed(window.handle, carrier)) {
                PluginLog.info("窗口已嵌入宿主窗口内部");
                return carrier;
            }
            Win32.destroy(carrier);
            PluginLog.info("无法嵌入宿主窗口内部,改用跟随宿主的独立窗口");
            return 0;
        } catch (LinkageError e) {
            // 接口存在但个别方法缺失
            PluginLog.warn("SWT 内部接口不可用,改用跟随宿主的独立窗口: %s", e.toString());
            return 0;
        }
    }

    /** 窗口是否已销毁 */
    boolean isDisposed() {
        return disposed || shell.isDisposed();
    }

    /** 参与层级比较的窗口:嵌入时是那个不属于 SWT 的父窗口,它与宿主自己的控件同级 */
    long handle() {
        return carrier != 0 ? carrier : shell.handle;
    }

    /** 相对宿主客户区的位置与大小 */
    Rectangle getBounds() {
        return new Rectangle(bounds.x, bounds.y, bounds.width, bounds.height);
    }

    Point getLocation() {
        return new Point(bounds.x, bounds.y);
    }

    void setBounds(int x, int y, int width, int height) {
        bounds = new Rectangle(x, y, Math.max(1, width), Math.max(1, height));
        apply();
    }

    void setBounds(Rectangle rectangle) {
        setBounds(rectangle.x, rectangle.y, rectangle.width, rectangle.height);
    }

    void setLocation(int x, int y) {
        bounds.x = x;
        bounds.y = y;
        apply();
    }

    /**
     * 只露出给定多边形之内的部分,多边形之外露出底下的宿主内容;仅无边框窗口可用。
     *
     * @param points 多边形顶点,相对本窗口左上角的像素坐标
     */
    void setShape(int[] points) {
        Region shape = new Region(shell.getDisplay());
        shape.add(points);
        shell.setRegion(shape);
        if (region != null) {
            region.dispose();
        }
        region = shape;
        if (carrier != 0) {
            // 父窗口也要同样裁剪:子窗口的可见范围不会超出父窗口
            Win32.clipToPolygon(carrier, points);
        }
    }

    void setVisible(boolean visible) {
        if (disposed) return;
        shown = visible;
        if (visible) {
            apply();
            if (carrier != 0) {
                Win32.show(carrier, true);
            }
            shell.setVisible(true);
            raise();
            repaintIfComposited();
        } else {
            // 不以 isVisible() 为条件:宿主最小化期间系统把独立窗口隐藏了,isVisible() 是 false,
            // 但这时收起仍要生效,否则宿主还原后面板又会冒出来。对已隐藏的窗口这两个调用没有副作用
            shell.setVisible(false);
            if (carrier != 0) {
                Win32.show(carrier, false);
            }
        }
    }

    boolean isVisible() {
        return !disposed && shell.isVisible();
    }

    /**
     * 是否处于"已显示"状态:只记本类 setVisible 的结果。
     * 宿主最小化时系统会把独立窗口隐藏,此时 {@link #isVisible()} 为 false,这里仍为 true。
     */
    boolean isShown() {
        return !disposed && shown;
    }

    /** 提到宿主窗口内其他窗口之上(在叠放层内部排到最上) */
    void raise() {
        raise(null);
    }

    /**
     * 提到最上面(在叠放层内部排到最上)。
     * 独立窗口模式下给出 below 时只插到它的正上方:不越过别的程序的窗口。
     */
    void raise(OverlayWindow below) {
        if (disposed) return;
        if (carrier != 0) {
            Win32.raise(carrier);
        } else {
            shell.moveAbove(below == null ? null : below.shell);
        }
        layer.moveToTop(this);
    }

    /** 宿主客户区大小变化时回调(窗口应重新校正自己的位置) */
    void setOnHostResize(Runnable action) {
        onHostResize = action;
    }

    /** 有人请求关闭窗口时回调;窗口本身不会被关闭 */
    void setOnCloseRequested(Runnable action) {
        onCloseRequested = action;
    }

    /** 窗口里有 JxBrowser 视图时置位:宿主移动停稳后通知它所在显示器可能变了 */
    void setTracksDisplayChange(boolean tracks) {
        tracksDisplayChange = tracks;
    }

    void dispose() {
        if (!disposed) {
            disposed = true;
            layer.unregister(this);
            if (!shell.isDisposed()) {
                shell.dispose();
            }
        }
        // 窗口已被连带销毁(例如宿主关闭)时这两样仍需释放
        if (region != null) {
            region.dispose();
            region = null;
        }
        Win32.destroy(carrier);
        carrier = 0;
    }

    // ---------- 由 OverlayLayer 调用 ----------

    /** 宿主移动后:子窗口自动跟随,独立窗口要贴过去 */
    void followHost() {
        if (carrier == 0) apply();
    }

    void hostResized() {
        if (carrier == 0) apply();
        if (onHostResize != null) onHostResize.run();
        // 宿主还原、缩放之后分层窗口的内容可能没了,补画一遍
        repaintIfComposited();
    }

    /** 分层窗口刚显示出来(或可能丢了内容)之后,连同里面的窗口立即重画一遍 */
    private void repaintIfComposited() {
        if (composited && !disposed) {
            Win32.repaintNow(carrier);
        }
    }

    /**
     * 原地挪 1 个像素再挪回。JxBrowser 靠窗口自己的移动/缩放事件得知所在显示器变了,
     * 而宿主整体移动时子窗口相对宿主没动,收不到这样的事件,这里替它补上。
     */
    void displayMayHaveChanged() {
        if (disposed || carrier == 0 || !tracksDisplayChange || !shell.isVisible()) return;
        Win32.move(shell.handle, 0, 1, bounds.width, bounds.height);
        Win32.move(shell.handle, 0, 0, bounds.width, bounds.height);
    }

    // ---------- 内部 ----------

    private void apply() {
        if (disposed) return;
        if (carrier != 0) {
            // 父窗口放在宿主客户区的目标位置,本窗口铺满父窗口(大小没变时不必再摆)
            Win32.move(carrier, bounds.x, bounds.y, bounds.width, bounds.height);
            if (filledWidth != bounds.width || filledHeight != bounds.height) {
                Win32.move(shell.handle, 0, 0, bounds.width, bounds.height);
                filledWidth = bounds.width;
                filledHeight = bounds.height;
            }
        } else if (!Win32.AVAILABLE || !Win32.minimized(host.handle)) {
            // 宿主最小化时它在屏幕外(-32000),以此算出的位置没有意义:保持原位,宿主还原后再就位
            Point origin = host.toDisplay(0, 0);
            shell.setBounds(origin.x + bounds.x, origin.y + bounds.y, bounds.width, bounds.height);
        }
    }
}
