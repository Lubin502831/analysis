package com.fundanalysis.plugin;

import org.eclipse.swt.internal.win32.OS;
import org.eclipse.swt.internal.win32.TCHAR;

/**
 * 用到的几个 Win32 调用,取自 SWT 自带的内部绑定(插件自己不带本地库)。
 * 只在 Windows 上加载;SWT 内部接口不可用时由调用方退回普通窗口。
 */
final class Win32 {

    /**
     * SWT 是否带有所需的内部接口(只有 Windows 版 SWT 才有)。
     * 不可用时不要调用本类的其他方法:叠放窗口会退回跟随宿主的独立窗口。
     */
    static final boolean AVAILABLE = detect();

    private Win32() {}

    private static boolean detect() {
        try {
            Class.forName("org.eclipse.swt.internal.win32.OS", false, Win32.class.getClassLoader());
            return true;
        } catch (LinkageError | ClassNotFoundException e) {
            return false;
        }
    }

    /** 窗口当前是否处于最小化状态 */
    static boolean minimized(long window) {
        return OS.IsIconic(window);
    }

    /**
     * 在 host 的客户区里建一个不属于 SWT 的子窗口,用作叠放窗口的父窗口。
     *
     * <p>它用的是系统自带的窗口类,SWT 没有登记这个窗口。这一点很关键:
     * SWT 的 {@code Composite.getChildren()} 是靠枚举真实的子窗口、再查每个窗口对应的控件得到的,
     * 查不到控件就跳过。所以挂在它下面的叠放窗口不会出现在宿主的"子控件"里,宿主的布局器碰不到它们。
     * (直接挂到宿主窗口下的话,叠放窗口会立刻被宿主的布局器当成子控件排布,还会挤占宿主自己的内容。)
     *
     * @return 窗口句柄,失败返回 0
     */
    static long createCarrier(long host) {
        return OS.CreateWindowEx(0, new TCHAR(0, "STATIC", true), null,
                OS.WS_CHILD | OS.WS_CLIPSIBLINGS | OS.WS_CLIPCHILDREN,
                0, 0, 0, 0, host, 0, OS.GetModuleHandle(null), null);
    }

    static void destroy(long window) {
        if (window != 0) {
            OS.DestroyWindow(window);
        }
    }

    /** 显示窗口,但不激活它 */
    static void show(long window, boolean visible) {
        OS.ShowWindow(window, visible ? OS.SW_SHOWNOACTIVATE : OS.SW_HIDE);
    }

    /**
     * 把 popup 窗口 window 改成 parent 的子窗口。
     * 顺序:先换成子窗口样式,再改父窗口,最后让新样式生效。
     * 没改成时把窗口恢复成原来的 popup 窗口并返回 false。
     */
    static boolean embed(long window, long parent) {
        if (window == 0 || parent == 0) return false;
        long style = OS.GetWindowLongPtr(window, OS.GWL_STYLE);
        long exStyle = OS.GetWindowLongPtr(window, OS.GWL_EXSTYLE);
        long childStyle = (style & ~(long) OS.WS_POPUP) | OS.WS_CHILD | OS.WS_CLIPSIBLINGS;
        long childExStyle = exStyle & ~(long) (OS.WS_EX_TOPMOST | OS.WS_EX_TOOLWINDOW
                | OS.WS_EX_APPWINDOW | OS.WS_EX_LAYERED);
        OS.SetWindowLongPtr(window, OS.GWL_STYLE, childStyle);
        OS.SetWindowLongPtr(window, OS.GWL_EXSTYLE, childExStyle);
        OS.SetParent(window, parent);
        // 改父窗口的过程中系统可能回调样式,所以之后再写一遍并强制重算边框
        OS.SetWindowLongPtr(window, OS.GWL_STYLE, childStyle);
        OS.SetWindowPos(window, OS.HWND_TOP, 0, 0, 0, 0,
                OS.SWP_NOMOVE | OS.SWP_NOSIZE | OS.SWP_NOACTIVATE | OS.SWP_FRAMECHANGED);
        if (OS.GetParent(window) == parent && (OS.GetWindowLongPtr(window, OS.GWL_STYLE) & OS.WS_CHILD) != 0) {
            return true;
        }
        OS.SetWindowLongPtr(window, OS.GWL_STYLE, style);
        OS.SetWindowLongPtr(window, OS.GWL_EXSTYLE, exStyle);
        OS.SetParent(window, parent);
        OS.SetWindowPos(window, OS.HWND_TOP, 0, 0, 0, 0,
                OS.SWP_NOMOVE | OS.SWP_NOSIZE | OS.SWP_NOACTIVATE | OS.SWP_FRAMECHANGED);
        return false;
    }

    /**
     * 把 window 裁成给定的多边形,多边形之外露出底下的宿主内容。
     *
     * @param points 多边形顶点,相对窗口左上角的像素坐标,依次为 x1,y1,x2,y2…
     */
    static void clipToPolygon(long window, int[] points) {
        long region = OS.CreatePolygonRgn(points, points.length / 2, OS.WINDING);
        if (region != 0) {
            OS.SetWindowRgn(window, region, true); // 成功后区域归系统所有
        }
    }

    /** z 序中紧挨着 window 之上的那个窗口,没有则返回 0 */
    static long above(long window) {
        return OS.GetWindow(window, OS.GW_HWNDPREV);
    }

    /** 把 window 提到同级窗口的最上面 */
    static void raise(long window) {
        OS.SetWindowPos(window, OS.HWND_TOP, 0, 0, 0, 0, OS.SWP_NOMOVE | OS.SWP_NOSIZE | OS.SWP_NOACTIVATE);
    }

    /**
     * 把窗口设成分层窗口(Windows 8 起子窗口也可以是分层的),返回是否设置成功。
     *
     * <p>分层窗口由系统单独合成:它挪动时不会露出底下的内容,它底下的窗口也就不必为它重绘。
     * 悬浮圆会被人来回拖,宿主内容重绘得越慢(大画布、图谱一类),普通子窗口就拖得越滞后;
     * 它的垫片窗口设成分层窗口后,宿主重绘多慢都与拖动无关。
     * 不透明度给 255,外形仍由窗口区域裁剪,这里只借用"单独合成"这一点。
     *
     * <p>只适合直接放在宿主里的那个垫片窗口,里面的子窗口不要再设成分层:
     * 分层窗口里的分层子窗口绘制到不了屏幕上(整个是一块黑);浏览器视图这类带硬件加速子窗口的控件
     * 也不能放进分层窗口。
     */
    static boolean composite(long window) {
        OS.SetWindowLongPtr(window, OS.GWL_EXSTYLE, OS.GetWindowLongPtr(window, OS.GWL_EXSTYLE) | OS.WS_EX_LAYERED);
        boolean layered = OS.SetLayeredWindowAttributes(window, 0, (byte) 0xFF, OS.LWA_ALPHA)
                && (OS.GetWindowLongPtr(window, OS.GWL_EXSTYLE) & OS.WS_EX_LAYERED) != 0;
        if (!layered) {
            OS.SetWindowLongPtr(window, OS.GWL_EXSTYLE,
                    OS.GetWindowLongPtr(window, OS.GWL_EXSTYLE) & ~(long) OS.WS_EX_LAYERED);
        }
        OS.SetWindowPos(window, 0, 0, 0, 0, 0,
                OS.SWP_NOMOVE | OS.SWP_NOSIZE | OS.SWP_NOZORDER | OS.SWP_NOACTIVATE | OS.SWP_FRAMECHANGED);
        return layered;
    }

    /**
     * 让分层窗口连同它的子窗口立即重画一遍。
     *
     * <p>分层窗口刚显示出来时不会自己画第一遍:内容是空的,看上去一块黑;之后任何一次重绘都正常。
     * 所以分层窗口每次显示出来之后都要显式触发一次。不带 RDW_ERASE,不擦背景,免得闪一下底色。
     */
    static void repaintNow(long window) {
        OS.RedrawWindow(window, null, 0, OS.RDW_INVALIDATE | OS.RDW_ALLCHILDREN | OS.RDW_UPDATENOW);
    }

    /**
     * 把子窗口放到其父窗口客户区内的指定位置(不改层级、不激活)。
     *
     * <p>不用 {@code Shell.setBounds}:SWT 会把它认定的父窗口上挂起的批量定位当成"稍后一起处理",
     * 请求可能被挂起到那时才生效。
     */
    static void move(long window, int x, int y, int width, int height) {
        OS.SetWindowPos(window, 0, x, y, width, height, OS.SWP_NOZORDER | OS.SWP_NOACTIVATE);
    }
}
