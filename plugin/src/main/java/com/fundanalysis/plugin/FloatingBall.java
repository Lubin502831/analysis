package com.fundanalysis.plugin;

import org.eclipse.swt.SWT;
import org.eclipse.swt.SWTException;
import org.eclipse.swt.graphics.Image;
import org.eclipse.swt.graphics.ImageData;
import org.eclipse.swt.graphics.PaletteData;
import org.eclipse.swt.graphics.Point;
import org.eclipse.swt.graphics.Rectangle;
import org.eclipse.swt.widgets.Display;
import org.eclipse.swt.widgets.Event;
import org.eclipse.swt.widgets.Listener;
import org.eclipse.swt.widgets.Menu;
import org.eclipse.swt.widgets.MenuItem;
import org.eclipse.swt.widgets.Shell;

/**
 * 悬浮圆:宿主窗口内可拖动的圆形入口。
 *
 * <p>窗口是宿主的子窗口(见 {@link OverlayWindow}),始终盖在宿主内容之上并被限制在宿主客户区内;
 * 单击触发回调,右键弹出菜单。功能页面展开期间悬浮球仍然显示,页面贴着它排布,再点一次即收起。
 *
 * <p>外观:墨色圆面、外圈一道白环,中间是「AI」字标(A 白色,I 薄荷色)。
 * 整张图逐像素算出来并做过抗锯齿,三个状态(常态、悬停、按下)各预渲染成一张;字标也是自己按多边形画的,
 * 不依赖系统字体。窗口的外形靠区域裁剪,最外一圈没法做半透明过渡,所以与背景相接的那一圈做成白色——
 * 在浅色的宿主里几乎看不出锯齿,在深色的宿主里就像地图标记的白边。
 * 悬停时白环内侧亮起一圈薄荷色细线、圆面略亮;按下时细线变暗、圆面更暗、字标往下沉一点。
 */
final class FloatingBall {

    private enum Look { NORMAL, HOVER, PRESSED }

    /**
     * 一套配色。
     *
     * @param ring        外圈白环
     * @param seam        白环内侧的一圈细线
     * @param top         圆面顶部的颜色
     * @param bottom      圆面底部的颜色
     * @param accent      字标里「I」的颜色
     * @param topLight    上缘内侧弧光的强度(0 到 1)
     * @param bottomShade 下缘内侧阴影的强度(0 到 1)
     */
    private record Palette(int[] ring, int[] seam, int[] top, int[] bottom, int[] accent,
            float topLight, float bottomShade) {}

    private static final int BASE_DIAMETER = 56;        // 96 DPI 下的直径(含白环)
    private static final int BASE_MARGIN = 28;          // 距宿主客户区边缘的默认间距
    private static final int BASE_DRAG_THRESHOLD = 4;   // 超过该位移判定为拖动而非点击
    private static final int BASE_RING = 2;             // 白环宽度(96 DPI 下的像素)
    private static final float BASE_SEAM = 1.5f;        // 白环内侧细线的宽度(96 DPI 下的像素)
    private static final float GLYPH_HEIGHT = 0.78f;    // 「AI」的高度(占圆面半径的比例)
    private static final int CIRCLE_POINTS = 120;
    private static final int SAMPLES = 4;               // 每个像素在每个方向上的超采样数(抗锯齿)
    private static final int[] WHITE = {0xFF, 0xFF, 0xFF};
    private static final int[] MINT = {0x3D, 0xDC, 0xB4};
    private static final int[] MINT_LIGHT = {0x54, 0xEA, 0xC6};
    private static final int[] MINT_DARK = {0x2A, 0xB9, 0x96};

    private static final Palette NORMAL = new Palette(WHITE, new int[] {0x0C, 0x0E, 0x12},
            new int[] {0x2C, 0x33, 0x3E}, new int[] {0x17, 0x1A, 0x20}, MINT, 0.16f, 0.18f);
    private static final Palette HOVER = new Palette(WHITE, MINT,
            new int[] {0x36, 0x3E, 0x4A}, new int[] {0x1C, 0x21, 0x28}, MINT_LIGHT, 0.20f, 0.16f);
    private static final Palette PRESSED = new Palette(new int[] {0xEE, 0xF1, 0xF5}, MINT_DARK,
            new int[] {0x1E, 0x22, 0x29}, new int[] {0x12, 0x14, 0x18}, MINT_DARK, 0.08f, 0.24f);

    /*
     * 字标「AI」:以大写字母的高度为 1,原点在左上角。
     * A 是外框去掉上方的三角孔(两腿之间、横杠之上)和下方的开口(两腿之间、横杠之下);I 是一根竖条。
     */
    private static final double[] A_OUTER = {0.345, 0, 0.435, 0, 0.78, 1, 0, 1};
    private static final double[] A_COUNTER = {0.375, 0.34, 0.405, 0.34, 0.4464, 0.60, 0.3336, 0.60};
    private static final double[] A_NOTCH = {0.2986, 0.82, 0.4814, 0.82, 0.51, 1, 0.27, 1};
    private static final double[] I_BAR = {0.88, 0, 1.18, 0, 1.18, 1, 0.88, 1};
    private static final double GLYPH_WIDTH = 1.18;

    private final Display display;
    private final Shell host;
    private final OverlayWindow window;
    private final Shell shell;
    private final Image[] images;
    private final int size;          // 窗口边长(圆直径 + 留白)
    private final int diameter;
    private final int pad;
    private final int ring;          // 白环宽度
    private final int seam;          // 白环内侧细线的宽度
    private final float cap;         // 「AI」的高度(像素)
    private final int dragThreshold;
    private final Runnable onClick;
    private final Runnable onDragged;
    private final Runnable onExit;

    private boolean hover;
    private boolean pressed;
    private boolean captured;
    private boolean dragged;
    private Point dragOrigin;
    private Point dragCursor;

    /**
     * @param onClick   单击(没有拖动)时调用
     * @param onDragged 拖动结束时调用
     * @param onExit    用户在右键菜单里选择退出插件
     */
    FloatingBall(Shell host, OverlayWindow window, Runnable onClick, Runnable onDragged, Runnable onExit) {
        this.host = host;
        this.window = window;
        this.shell = window.shell;
        this.onClick = onClick;
        this.onDragged = onDragged;
        this.onExit = onExit;
        this.display = host.getDisplay();
        double scale = Ui.scale(host);
        this.diameter = Math.max(24, Ui.px(host, BASE_DIAMETER));
        this.pad = Math.max(1, Ui.px(host, 2));
        this.size = diameter + pad * 2;
        this.ring = Math.max(2, Math.round((float) (BASE_RING * scale)));
        this.seam = Math.max(1, (int) Math.round(BASE_SEAM * scale));
        this.cap = (diameter / 2f - ring - seam) * GLYPH_HEIGHT;
        this.dragThreshold = Math.max(2, Ui.px(host, BASE_DRAG_THRESHOLD));
        this.images = new Image[] {render(Look.NORMAL), render(Look.HOVER), render(Look.PRESSED)};

        // 圆形之外的角落不显示,露出底下的宿主内容
        window.setShape(circle(size / 2, size / 2, diameter / 2));
        // 与宿主内容相接的那一圈是白环:窗口底色也用白色,区域边缘被裁掉一半的像素融进白环里,不发暗边
        shell.setBackground(display.getSystemColor(SWT.COLOR_WHITE));
        shell.setToolTipText("资金流水智能研判(点击展开,可拖动)");
        shell.setCursor(display.getSystemCursor(SWT.CURSOR_HAND));
        shell.addListener(SWT.Paint, e -> e.gc.drawImage(images[look().ordinal()], 0, 0));
        shell.addListener(SWT.MouseEnter, e -> {
            hover = true;
            redraw();
        });
        shell.addListener(SWT.MouseExit, e -> {
            if (!pressed) {
                hover = false;
                redraw();
            }
        });
        shell.addListener(SWT.MouseDown, this::onMouseDown);
        shell.addListener(SWT.MouseMove, this::onMouseMove);
        shell.addListener(SWT.MouseUp, this::onMouseUp);
        shell.addListener(SWT.Dispose, e -> freeResources());
        createMenu();

        window.setBounds(new Rectangle(0, 0, size, size));
        placeDefault();
        // 用 setVisible 而非 open():挂载时不抢走宿主窗口的焦点
        window.setVisible(true);
        window.setOnHostResize(this::clampInPlace);
    }

    boolean isVisible() {
        return window.isVisible();
    }

    boolean isDisposed() {
        return shell.isDisposed();
    }

    /** 相对宿主客户区的位置与大小 */
    Rectangle getBounds() {
        return window.getBounds();
    }

    void setVisible(boolean visible) {
        if (isDisposed()) return;
        if (visible) {
            clampInPlace();
        }
        window.setVisible(visible);
    }

    /** 提到功能面板之上(展开时仍能看到并点击悬浮球) */
    void toFront() {
        window.raise();
    }

    void dispose() {
        window.dispose();
    }

    // ---------- 事件 ----------

    private void onMouseDown(Event event) {
        if (event.button != 1) return;
        pressed = true;
        dragged = false;
        hover = true;
        dragOrigin = window.getLocation();
        dragCursor = display.getCursorLocation();
        try {
            shell.setCapture(true); // 拖出窗口后仍能收到移动/抬起事件
            captured = true;
        } catch (SWTException ignored) {
            // 无法捕获时拖动只在窗口内生效
        }
        redraw();
    }

    private void onMouseMove(Event event) {
        if (!pressed || dragCursor == null) return;
        Point cursor = display.getCursorLocation();
        int dx = cursor.x - dragCursor.x;
        int dy = cursor.y - dragCursor.y;
        if (!dragged && Math.hypot(dx, dy) < dragThreshold) return;
        dragged = true;
        hover = false;
        Point at = clamp(dragOrigin.x + dx, dragOrigin.y + dy);
        window.setLocation(at.x, at.y);
    }

    private void onMouseUp(Event event) {
        if (event.button == 3) {
            showMenu(event.x, event.y);
            return;
        }
        if (event.button != 1 || !pressed) return;
        boolean wasDragged = dragged;
        pressed = false;
        hover = false;
        releaseCapture();
        redraw();
        if (wasDragged) {
            onDragged.run();
        } else {
            onClick.run();
        }
    }

    private void releaseCapture() {
        if (!captured) return;
        captured = false;
        try {
            shell.setCapture(false);
        } catch (SWTException ignored) {
            // 捕获已丢失
        }
    }

    private void createMenu() {
        Menu menu = new Menu(shell, SWT.POP_UP);
        MenuItem open = new MenuItem(menu, SWT.PUSH);
        open.setText("打开 / 收起资金流水智能研判");
        open.addListener(SWT.Selection, e -> onClick.run());
        new MenuItem(menu, SWT.SEPARATOR);
        MenuItem quit = new MenuItem(menu, SWT.PUSH);
        quit.setText("退出插件");
        quit.addListener(SWT.Selection, e -> onExit.run());
        shell.setMenu(menu);
    }

    private void showMenu(int x, int y) {
        Menu menu = shell.getMenu();
        if (menu == null || menu.isDisposed()) return;
        releaseCapture();
        pressed = false;
        redraw();
        Point location = shell.toDisplay(x, y);
        menu.setLocation(location.x, location.y);
        menu.setVisible(true);
    }

    // ---------- 位置(相对宿主客户区) ----------

    /** 宿主客户区大小变化后仍然留在客户区内 */
    private void clampInPlace() {
        if (isDisposed()) return;
        Point current = window.getLocation();
        Point safe = clamp(current.x, current.y);
        if (!safe.equals(current)) {
            window.setLocation(safe.x, safe.y);
        }
    }

    /** 初始位置:宿主客户区右下角 */
    private void placeDefault() {
        Rectangle client = host.getClientArea();
        int margin = Ui.px(host, BASE_MARGIN);
        Point at = clamp(client.width - size - margin, client.height - size - margin);
        window.setLocation(at.x, at.y);
    }

    /** 限制在宿主客户区内 */
    private Point clamp(int x, int y) {
        if (host.isDisposed() || host.getMinimized()) return new Point(x, y);
        Rectangle client = host.getClientArea();
        int maxX = Math.max(0, client.width - size);
        int maxY = Math.max(0, client.height - size);
        return new Point(Math.max(0, Math.min(maxX, x)), Math.max(0, Math.min(maxY, y)));
    }

    // ---------- 绘制 ----------

    private Look look() {
        return pressed ? Look.PRESSED : hover ? Look.HOVER : Look.NORMAL;
    }

    private static Palette palette(Look look) {
        return switch (look) {
            case HOVER -> HOVER;
            case PRESSED -> PRESSED;
            default -> NORMAL;
        };
    }

    private void redraw() {
        if (!isDisposed()) {
            shell.redraw();
        }
    }

    /** 外观预渲染成图片,绘制时直接贴图,避免闪烁 */
    private Image render(Look look) {
        Palette p = palette(look);
        int glyphShift = look == Look.PRESSED ? seam : 0;
        ImageData data = new ImageData(size, size, 24, new PaletteData(0xFF, 0xFF00, 0xFF0000));
        for (int y = 0; y < size; y++) {
            for (int x = 0; x < size; x++) {
                int red = 0;
                int green = 0;
                int blue = 0;
                for (int sy = 0; sy < SAMPLES; sy++) {
                    for (int sx = 0; sx < SAMPLES; sx++) {
                        int pixel = shade(p, x + (sx + 0.5f) / SAMPLES, y + (sy + 0.5f) / SAMPLES, glyphShift);
                        red += pixel & 0xFF;
                        green += (pixel >> 8) & 0xFF;
                        blue += (pixel >> 16) & 0xFF;
                    }
                }
                int count = SAMPLES * SAMPLES;
                data.setPixel(x, y, Math.round((float) red / count) | (Math.round((float) green / count) << 8)
                        | (Math.round((float) blue / count) << 16));
            }
        }
        return new Image(display, data);
    }

    /**
     * 窗口上 (x, y) 处的颜色(0x00BBGGRR)。由外向内依次是白环、细线、圆面;
     * 圆面的颜色自上而下从 top 渐变到 bottom,上缘内侧有一道弧光、下缘内侧有一点阴影;圆面正中是「AI」字标。
     * 各处边界靠超采样得到抗锯齿。
     *
     * @param glyphShift 字标往下挪多少像素(按下时下沉一点)
     */
    private int shade(Palette p, float x, float y, int glyphShift) {
        float centre = size / 2f;
        float dx = x - centre;
        float dy = y - centre;
        float radius = (float) Math.hypot(dx, dy);
        float outer = diameter / 2f;
        float discR = outer - ring - seam;
        if (radius >= outer - ring) {
            return pack(p.ring());
        }
        if (radius >= discR) {
            return pack(p.seam());
        }
        int letter = letter(dx / cap + GLYPH_WIDTH / 2, (y - glyphShift - centre) / cap + 0.5);
        if (letter == 1) {
            return pack(WHITE);
        }
        if (letter == 2) {
            return pack(p.accent());
        }
        float height = (dy / discR + 1) / 2;                        // 圆面顶部 0 → 底部 1
        float edge = smooth((radius / discR - 0.70f) / 0.30f);       // 只在靠近边缘处显现
        float upper = Math.max(0, -dy / discR);
        float lower = Math.max(0, dy / discR);
        float light = p.topLight() * edge * upper * upper;           // 上缘弧光
        float shade = p.bottomShade() * edge * lower * lower;        // 下缘阴影
        float r = channel(p.top(), p.bottom(), 0, height);
        float g = channel(p.top(), p.bottom(), 1, height);
        float b = channel(p.top(), p.bottom(), 2, height);
        r += (0xFF - r) * light - r * shade;
        g += (0xFF - g) * light - g * shade;
        b += (0xFF - b) * light - b * shade;
        return Math.round(r) | (Math.round(g) << 8) | (Math.round(b) << 16);
    }

    /** 字标坐标 (x, y) 处落在哪个字母上:0 没有,1 是 A,2 是 I */
    private static int letter(double x, double y) {
        if (y < 0 || y > 1 || x < 0 || x > GLYPH_WIDTH) return 0;
        if (x >= I_BAR[0]) return inside(I_BAR, x, y) ? 2 : 0;
        if (inside(A_OUTER, x, y) && !inside(A_COUNTER, x, y) && !inside(A_NOTCH, x, y)) return 1;
        return 0;
    }

    /** 点是否在凸多边形 quad 里(顶点依次是 x0,y0,x1,y1,…,按顺序绕一圈) */
    private static boolean inside(double[] quad, double x, double y) {
        int side = 0;
        for (int i = 0; i < quad.length; i += 2) {
            int j = (i + 2) % quad.length;
            double cross = (quad[j] - quad[i]) * (y - quad[i + 1])
                    - (quad[j + 1] - quad[i + 1]) * (x - quad[i]);
            if (cross == 0) continue; // 在边的延长线上
            int current = cross > 0 ? 1 : -1;
            if (side == 0) {
                side = current;
            } else if (side != current) {
                return false;
            }
        }
        return true;
    }

    /** top、bottom 两个颜色在第 index 个通道上按 t(0 到 1)插值 */
    private static float channel(int[] top, int[] bottom, int index, float t) {
        return top[index] + (bottom[index] - top[index]) * t;
    }

    private static int pack(int[] rgb) {
        return rgb[0] | (rgb[1] << 8) | (rgb[2] << 16);
    }

    /** 把 0 到 1 以外的值截掉,并让两端过渡得平滑一些 */
    private static float smooth(float t) {
        t = Math.max(0, Math.min(1, t));
        return t * t * (3 - 2 * t);
    }

    /** 内接正多边形近似圆,用作窗口区域 */
    private static int[] circle(int cx, int cy, int radius) {
        int[] points = new int[CIRCLE_POINTS * 2];
        for (int i = 0; i < CIRCLE_POINTS; i++) {
            double angle = 2 * Math.PI * i / CIRCLE_POINTS;
            points[2 * i] = cx + (int) Math.round(radius * Math.cos(angle));
            points[2 * i + 1] = cy + (int) Math.round(radius * Math.sin(angle));
        }
        return points;
    }

    /** 释放图形资源;Display 已关闭时系统已回收,跳过 */
    private void freeResources() {
        if (display.isDisposed()) return;
        for (Image image : images) {
            image.dispose();
        }
    }
}
