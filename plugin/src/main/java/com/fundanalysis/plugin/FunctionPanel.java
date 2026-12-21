package com.fundanalysis.plugin;

import org.eclipse.swt.SWT;
import org.eclipse.swt.events.SelectionAdapter;
import org.eclipse.swt.events.SelectionEvent;
import org.eclipse.swt.graphics.Color;
import org.eclipse.swt.graphics.Font;
import org.eclipse.swt.graphics.Rectangle;
import org.eclipse.swt.layout.FillLayout;
import org.eclipse.swt.layout.GridData;
import org.eclipse.swt.layout.GridLayout;
import org.eclipse.swt.widgets.Button;
import org.eclipse.swt.widgets.Composite;
import org.eclipse.swt.widgets.Control;
import org.eclipse.swt.widgets.Display;
import org.eclipse.swt.widgets.Label;
import org.eclipse.swt.widgets.Shell;

import java.util.function.Supplier;

/**
 * 功能面板:嵌在宿主窗口内、贴着悬浮球展开的功能页面。
 *
 * <p>面板没有标题栏和窗口边框,是宿主的子窗口(见 {@link OverlayWindow}),盖在宿主内容之上。
 * 收起只是隐藏,页面状态(当前案件、问答上下文)在收起/展开之间保留。
 * 页面控件铺满面板;加载/出错时在其上叠一层遮罩。
 */
final class FunctionPanel {

    private static final int BASE_WIDTH = 1280;    // 96 DPI 下的首选大小
    private static final int BASE_HEIGHT = 860;
    private static final int BASE_MARGIN = 12;     // 距宿主客户区边缘的最小间距
    private static final int BASE_GAP = 8;         // 与悬浮球的间距
    private static final int BORDER = 1;           // 描边宽度,用来把面板和宿主内容分开

    private final Shell host;
    private final OverlayWindow window;
    private final Composite root;
    private final Color background;
    private final Color border;
    private final Color textColor;
    private final Font overlayFont;
    /** 悬浮球当前的位置(相对宿主客户区),面板贴着它排布 */
    private final Supplier<Rectangle> anchor;

    private Composite overlay;
    private Label message;
    private Button retry;
    private Runnable retryAction;
    private volatile boolean overlayVisible;
    /** 遮罩正显示着"接收主程序的流水"的进度时的文字;null 表示遮罩上不是它 */
    private volatile String importText;

    /**
     * @param anchor           悬浮球当前的位置(相对宿主客户区),面板贴着它排布
     * @param onCloseRequested 有人请求关闭面板窗口时调用(窗口不会被关闭,只收起)
     */
    FunctionPanel(Shell host, OverlayWindow window, Supplier<Rectangle> anchor, Runnable onCloseRequested) {
        this.host = host;
        this.window = window;
        this.anchor = anchor;
        Display display = host.getDisplay();
        this.background = Ui.color(display, 0xEE, 0xF1, 0xF6); // 与页面底色一致
        this.border = Ui.color(display, 0xC3, 0xCC, 0xD9);
        this.textColor = Ui.color(display, 0x1F, 0x2D, 0x3D);
        this.overlayFont = new Font(display, "Microsoft YaHei", 12, SWT.NORMAL);

        // 内容容器铺满窗口;容器内不用布局器——页面控件与遮罩叠放、各自铺满
        window.shell.setLayout(new FillLayout());
        root = new Composite(window.shell, SWT.NONE);
        root.setBackground(border);
        root.addListener(SWT.Resize, e -> fill());
        // JxBrowser 视图在这个窗口里:宿主移动后要让它知道所在显示器可能变了
        window.setTracksDisplayChange(true);
        // 页面里的 Esc 被 SWT 当成"关闭对话框"时,面板窗口只收起、不销毁(页面状态保留)
        window.setOnCloseRequested(onCloseRequested);
    }

    boolean isDisposed() {
        return window.isDisposed();
    }

    boolean isVisible() {
        return window.isVisible();
    }

    /** 加载/出错遮罩是否显示(任意线程可读) */
    boolean isOverlayVisible() {
        return overlayVisible;
    }

    /** 页面控件的挂载容器 */
    Composite contentParent() {
        return root;
    }

    /** 展开:贴着悬浮球就位并显示;宿主最小化时先保持原位,还原后再排布 */
    void show() {
        if (!host.getMinimized()) {
            window.setBounds(placeNear(anchor.get()));
        }
        bringOverlayToFront();
        window.setVisible(true);
    }

    /** 贴着悬浮球的当前位置重新排布(悬浮球被拖动、宿主客户区大小变化、宿主从最小化恢复之后) */
    void refit() {
        if (window.isVisible() && !host.getMinimized()) {
            window.setBounds(placeNear(anchor.get()));
        }
    }

    void hide() {
        window.setVisible(false);
    }

    /** 页面控件已挂载:铺满并把遮罩留在最上层 */
    void pageMounted() {
        fill();
        bringOverlayToFront();
    }

    void showLoading(String text) {
        showOverlay(text, null);
    }

    void showError(String text, Runnable action) {
        showOverlay(text, action);
    }

    void hideOverlay() {
        importText = null;
        overlayVisible = false;
        if (overlay != null && !overlay.isDisposed()) {
            overlay.setVisible(false);
        }
    }

    /**
     * 主程序正往案件里写流水:遮罩显示进度。正在显示错误时不覆盖(错误上带着「重试」按钮)。
     */
    void showImportProgress(String text) {
        if (overlayVisible && retryAction != null) return;
        showOverlay(text, null);
        importText = text;
    }

    /** 进度结束:遮罩还显示着它时撤下;期间换成了别的加载提示或出错的,不动 */
    void hideImportProgress() {
        if (importText == null) return;
        importText = null;
        if (overlayVisible && retryAction == null) {
            hideOverlay();
        }
    }

    void dispose() {
        window.dispose();
        if (!host.getDisplay().isDisposed()) {
            background.dispose();
            border.dispose();
            textColor.dispose();
            overlayFont.dispose();
        }
    }

    // ---------- 位置(相对宿主客户区) ----------

    /**
     * 面板的位置:朝宿主内侧贴着悬浮球展开——悬浮球在右半边就靠右,在下半边就排在它上方。
     * 首选大小放不进宿主客户区时缩小;悬浮球旁边连半个面板的高度都腾不出时,
     * 面板占满可用高度,由悬浮球压在面板上面。
     */
    private Rectangle placeNear(Rectangle ball) {
        Rectangle client = host.getClientArea();
        int margin = Ui.px(host, BASE_MARGIN);
        int gap = Ui.px(host, BASE_GAP);
        int availX = margin;
        int availY = margin;
        int availWidth = Math.max(1, client.width - margin * 2);
        int availHeight = Math.max(1, client.height - margin * 2);
        int width = Math.min(Ui.px(host, BASE_WIDTH), availWidth);
        int height = Math.min(Ui.px(host, BASE_HEIGHT), availHeight);

        boolean right = ball.x + ball.width / 2 >= client.width / 2;
        boolean lower = ball.y + ball.height / 2 >= client.height / 2;
        int x = right ? availX + availWidth - width : availX;
        int half = Math.min(height, Math.max(1, availHeight / 2));
        int y;
        if (lower) {
            int roomAbove = ball.y - gap - availY;
            if (roomAbove >= half) {
                height = Math.min(height, roomAbove);
                y = ball.y - gap - height;
            } else {
                y = availY + availHeight - height;
            }
        } else {
            int roomBelow = availY + availHeight - (ball.y + ball.height) - gap;
            if (roomBelow >= half) {
                height = Math.min(height, roomBelow);
                y = ball.y + ball.height + gap;
            } else {
                y = availY;
            }
        }
        return new Rectangle(x, y, width, height);
    }

    /** 页面控件与遮罩都铺满面板,留出描边 */
    private void fill() {
        if (root.isDisposed()) return;
        Rectangle area = root.getClientArea();
        Rectangle inner = new Rectangle(BORDER, BORDER,
                Math.max(0, area.width - BORDER * 2), Math.max(0, area.height - BORDER * 2));
        for (Control child : root.getChildren()) {
            child.setBounds(inner);
        }
    }

    // ---------- 遮罩 ----------

    private void showOverlay(String text, Runnable action) {
        importText = null; // 遮罩上换成别的内容了,入库进度结束时不再撤它
        ensureOverlay();
        message.setText(text);
        retryAction = action;
        retry.setVisible(action != null);
        overlayVisible = true;
        overlay.setVisible(true);
        bringOverlayToFront();
        overlay.layout(true);
    }

    private void ensureOverlay() {
        if (overlay != null && !overlay.isDisposed()) return;
        overlay = new Composite(root, SWT.NONE);
        overlay.setBackground(background);
        GridLayout grid = new GridLayout(1, false);
        grid.marginWidth = Ui.px(host, 48);
        grid.marginHeight = 0;
        grid.verticalSpacing = Ui.px(host, 14);
        overlay.setLayout(grid);
        spacer(); // 上下留白撑开,内容垂直居中
        message = new Label(overlay, SWT.WRAP | SWT.CENTER);
        message.setBackground(background);
        message.setForeground(textColor);
        message.setFont(overlayFont);
        GridData messageData = new GridData(SWT.CENTER, SWT.CENTER, false, false);
        messageData.widthHint = Ui.px(host, 560);
        message.setLayoutData(messageData);
        retry = new Button(overlay, SWT.PUSH);
        retry.setText("重试");
        retry.setLayoutData(new GridData(SWT.CENTER, SWT.CENTER, false, false));
        retry.addSelectionListener(new SelectionAdapter() {
            @Override
            public void widgetSelected(SelectionEvent event) {
                Runnable action = retryAction;
                if (action != null) {
                    action.run();
                }
            }
        });
        spacer();
        fill();
    }

    private void spacer() {
        Label label = new Label(overlay, SWT.NONE);
        label.setBackground(background);
        label.setLayoutData(new GridData(SWT.FILL, SWT.FILL, true, true));
    }

    private void bringOverlayToFront() {
        if (overlay != null && !overlay.isDisposed()) {
            overlay.moveAbove(null);
        }
    }
}
