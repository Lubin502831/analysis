package com.fundanalysis.plugin;

import org.eclipse.swt.SWT;
import org.eclipse.swt.widgets.Display;
import org.eclipse.swt.widgets.Event;
import org.eclipse.swt.widgets.Listener;
import org.eclipse.swt.widgets.Shell;

import java.util.ArrayList;
import java.util.List;

/**
 * 宿主窗口上的叠放层:管理盖在宿主内容之上的窗口(悬浮圆、功能面板)。
 *
 * <p>窗口的位置统一用相对宿主客户区的坐标,宿主移动、缩放时由本类让它们就位。
 * 宿主最小化、还原时 SWT 不发移动/缩放事件,独立窗口模式下的还原也由这里处理。
 *
 * <p>层级靠定期检查来维持(见 {@link #CHECK_INTERVAL_MS}):嵌入宿主的窗口与宿主自己的控件是同级窗口,
 * 宿主后来创建或抬升的控件会插到它们上面;独立窗口模式下,键盘焦点一进页面,面板窗口就会被系统提到最前。
 */
final class OverlayLayer {

    /** 宿主移动停稳后,通知带页面控件的窗口"所在显示器可能变了" */
    private static final int SETTLE_DELAY_MS = 150;
    /** 定期检查的间隔:层级是否正确、宿主是否刚从最小化恢复 */
    private static final int CHECK_INTERVAL_MS = 200;

    private final Shell host;
    private final Display display;
    /** 是否把窗口嵌进宿主窗口内部;否则用贴着宿主移动的独立窗口 */
    private final boolean embed;
    /** 自下而上 */
    private final List<OverlayWindow> windows = new ArrayList<>();
    private final Listener hostListener = this::onHostEvent;
    private final Runnable check = this::periodicCheck;
    private final Runnable settle = this::displayMayHaveChanged;
    private Runnable onHostResized;
    private boolean hostMinimized;
    private boolean checkScheduled;
    private boolean settleScheduled;
    private boolean disposed;

    OverlayLayer(Shell host, boolean embed) {
        this.host = host;
        this.display = host.getDisplay();
        this.embed = embed;
        host.addListener(SWT.Move, hostListener);
        host.addListener(SWT.Resize, hostListener);
    }

    OverlayWindow createWindow(int style) {
        return createWindow(style, false);
    }

    /**
     * @param floats 会被频繁拖动的窗口传 true:嵌入后设成分层窗口,拖动时不会迫使底下的宿主内容重绘
     */
    OverlayWindow createWindow(int style, boolean floats) {
        return new OverlayWindow(this, host, style, embed, floats);
    }

    /**
     * 宿主客户区大小变化、且各窗口都已各自就位之后调用。
     * 需要参照别的窗口定位的窗口(功能面板贴着悬浮球)在这里重新排布。
     */
    void setOnHostResized(Runnable action) {
        onHostResized = action;
    }

    void dispose() {
        if (disposed) return;
        disposed = true;
        if (!host.isDisposed()) {
            host.removeListener(SWT.Move, hostListener);
            host.removeListener(SWT.Resize, hostListener);
        }
        if (!display.isDisposed()) {
            display.timerExec(-1, check);
            display.timerExec(-1, settle);
        }
    }

    // ---------- 窗口登记 ----------

    void register(OverlayWindow window) {
        windows.add(window);
        checkOrder();
        scheduleCheck();
    }

    void unregister(OverlayWindow window) {
        windows.remove(window);
    }

    void moveToTop(OverlayWindow window) {
        windows.remove(window);
        windows.add(window);
        scheduleCheck(); // 窗口重新显示时,定时器可能已经停了
    }

    // ---------- 宿主事件 ----------

    private void onHostEvent(Event event) {
        if (disposed) return;
        if (event.type == SWT.Move) {
            for (OverlayWindow window : windows) {
                window.followHost();
            }
            scheduleSettle();
        } else {
            allResized();
        }
    }

    /** 宿主客户区大小变化(或刚从最小化恢复)之后:各窗口先各自就位,再让参照别的窗口的窗口重新排布 */
    private void allResized() {
        for (OverlayWindow window : windows) {
            window.hostResized();
        }
        if (onHostResized != null) {
            onHostResized.run();
        }
        checkOrder();
        scheduleCheck();
    }

    private void scheduleSettle() {
        if (settleScheduled || disposed) return;
        settleScheduled = true;
        display.timerExec(SETTLE_DELAY_MS, settle);
    }

    private void displayMayHaveChanged() {
        settleScheduled = false;
        if (disposed) return;
        for (OverlayWindow window : windows) {
            window.displayMayHaveChanged();
        }
    }

    // ---------- 定期检查 ----------

    private void periodicCheck() {
        checkScheduled = false;
        followIfRestored();
        checkOrder();
        scheduleCheck();
    }

    /**
     * 宿主刚从最小化恢复时让所有窗口重新就位。
     * SWT 不为最小化/还原发移动、缩放事件,只能在这里比对状态;
     * 独立窗口在宿主最小化期间不定位(见 OverlayWindow.apply),恢复后要补上。
     */
    private void followIfRestored() {
        boolean minimized = Win32.minimized(host.handle);
        boolean restored = hostMinimized && !minimized;
        hostMinimized = minimized;
        if (restored) {
            allResized();
        }
    }

    /** 有"已显示"的窗口时才安排下一次检查;都隐藏后定时器自然停下 */
    private void scheduleCheck() {
        if (checkScheduled || disposed || !Win32.AVAILABLE || !anyShown()) return;
        checkScheduled = true;
        display.timerExec(CHECK_INTERVAL_MS, check);
    }

    /**
     * 是否有已显示的窗口。这里不看 isVisible():独立窗口模式下宿主一最小化,系统把它们隐藏,
     * isVisible() 就全是 false,定时器会就此停下,还原后再也没人纠正层级。
     */
    private boolean anyShown() {
        for (OverlayWindow window : windows) {
            if (window.isShown()) return true;
        }
        return false;
    }

    /**
     * 按登记顺序(自下而上)检查:窗口之上如果有本该在它下面的窗口,就把它重新提上去。
     * 嵌入的窗口与宿主的控件同级,上面有宿主的控件时也一并提到最上;
     * 独立窗口之上是别的程序很正常,只在插件自己的窗口之间纠正,并且只插到紧邻的那个窗口之上。
     * 顺序正确时不做任何操作。
     */
    private void checkOrder() {
        if (disposed || !Win32.AVAILABLE) return;
        List<OverlayWindow> order = new ArrayList<>(windows);
        for (int index = 0; index < order.size(); index++) {
            OverlayWindow window = order.get(index);
            if (!window.isVisible()) continue;
            for (long above = Win32.above(window.handle()); above != 0; above = Win32.above(above)) {
                int other = indexOf(order, above);
                if (other < 0 ? embed : other < index) {
                    window.raise(!embed && index > 0 ? order.get(index - 1) : null);
                    break;
                }
            }
        }
    }

    private static int indexOf(List<OverlayWindow> order, long handle) {
        for (int i = 0; i < order.size(); i++) {
            if (order.get(i).handle() == handle) return i;
        }
        return -1;
    }
}
