package com.fundanalysis.plugin;

import org.eclipse.swt.graphics.Color;
import org.eclipse.swt.widgets.Display;
import org.eclipse.swt.widgets.Monitor;
import org.eclipse.swt.widgets.Shell;

/** SWT 工具:DPI 缩放与线程切换 */
final class Ui {

    private Ui() {}

    /**
     * 相对 100% 显示缩放的比例。
     *
     * <p>SWT 在 Windows 上使用物理像素坐标,而 {@code Device.getDPI()} 恒为 96,
     * 真实缩放要从显示器上取:{@code Monitor.getZoom()} 返回 125 即 125%。
     */
    static double scale(Display display) {
        return display.isDisposed() ? 1.0 : zoom(display.getPrimaryMonitor());
    }

    /** 窗口所在显示器的缩放比例(多显示器缩放不同时以窗口所在屏为准) */
    static double scale(Shell shell) {
        return shell.isDisposed() ? 1.0 : zoom(shell.getMonitor());
    }

    private static double zoom(Monitor monitor) {
        return Math.max(1.0, monitor.getZoom() / 100.0);
    }

    /** 把 100% 缩放下的像素值换算为当前显示缩放下的像素值 */
    static int px(Display display, int base) {
        return Math.round((float) (base * scale(display)));
    }

    static int px(Shell shell, int base) {
        return Math.round((float) (base * scale(shell)));
    }

    static boolean isUiThread(Display display) {
        return display.getThread() == Thread.currentThread();
    }

    /** 投递到 UI 线程执行;Display 已释放时忽略 */
    static void async(Display display, Runnable task) {
        if (display.isDisposed()) return;
        display.asyncExec(() -> {
            if (!display.isDisposed()) {
                task.run();
            }
        });
    }

    /** 在 UI 线程执行并等待完成;当前已在 UI 线程时直接执行 */
    static void sync(Display display, Runnable task) {
        if (display.isDisposed()) {
            throw new IllegalStateException("SWT Display 已释放");
        }
        if (isUiThread(display)) {
            task.run();
        } else {
            display.syncExec(() -> {
                if (!display.isDisposed()) {
                    task.run();
                }
            });
        }
    }

    static Color color(Display display, int red, int green, int blue) {
        return new Color(display, red, green, blue);
    }
}
