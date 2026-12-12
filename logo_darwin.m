#import "logo_darwin.h"

// D6「白胶囊 · 绿点」：64×64 网格（y 朝上），就是语泡气泡本身的样子——
//   白胶囊 (3, 16, 58, 32) 圆角 16，细描边；左边绿点 (19, 32) r7.5；右边两行字（第二行淡一些）。
static const CGFloat kCapX = 3, kCapY = 16, kCapW = 58, kCapH = 32;

// 按变换 t（64 网格 → 目标坐标，缩放为 s）画 logo。strokeAlpha 是胶囊描边的不透明度。
static void drawLogo(NSAffineTransform *t, CGFloat s, BOOL templ, CGFloat strokeAlpha, CGFloat strokeWidth) {
    NSBezierPath *cap = [NSBezierPath bezierPathWithRoundedRect:NSMakeRect(kCapX, kCapY, kCapW, kCapH) xRadius:16 yRadius:16];
    NSBezierPath *dot = [NSBezierPath bezierPathWithOvalInRect:NSMakeRect(19 - 7.5, 32 - 7.5, 15, 15)];
    NSBezierPath *line1 = [NSBezierPath bezierPathWithRoundedRect:NSMakeRect(31, 34, 22, 4.5) xRadius:2.25 yRadius:2.25];
    NSBezierPath *line2 = [NSBezierPath bezierPathWithRoundedRect:NSMakeRect(31, 25.5, 14, 4.5) xRadius:2.25 yRadius:2.25];
    for (NSBezierPath *p in @[cap, dot, line1, line2]) [p transformUsingAffineTransform:t];

    [NSGraphicsContext saveGraphicsState];
    if (templ) {
        // 菜单栏模板图：实心胶囊，点和字镂空
        [[NSColor blackColor] setFill];
        [cap fill];
        [[NSGraphicsContext currentContext] setCompositingOperation:NSCompositingOperationDestinationOut];
        [dot fill];
        [line1 fill];
        [[NSColor colorWithWhite:0 alpha:0.55] setFill];
        [line2 fill];
    } else {
        [[NSColor whiteColor] setFill];
        [cap fill];
        [[NSColor colorWithWhite:0 alpha:strokeAlpha] setStroke];
        cap.lineWidth = strokeWidth * s;
        [cap stroke];
        [[NSColor colorWithSRGBRed:0x34/255.0 green:0xC7/255.0 blue:0x59/255.0 alpha:1] setFill];
        [dot fill];
        [[NSColor colorWithSRGBRed:0x1d/255.0 green:0x1d/255.0 blue:0x1f/255.0 alpha:1] setFill];
        [line1 fill];
        [[NSColor colorWithSRGBRed:0x1d/255.0 green:0x1d/255.0 blue:0x1f/255.0 alpha:0.4] setFill];
        [line2 fill];
    }
    [NSGraphicsContext restoreGraphicsState];
}

void lb_draw_logo(NSRect rect, BOOL templ) {
    CGFloat s = MIN(rect.size.width, rect.size.height) / 64.0;
    NSAffineTransform *t = [NSAffineTransform transform];
    [t translateXBy:NSMidX(rect) - 32 * s yBy:NSMidY(rect) - 32 * s];
    [t scaleBy:s];
    drawLogo(t, s, templ, 0.12, 1.2);
}

// 菜单栏图标：胶囊又扁又宽，放进正方形会显得小一圈；按胶囊比例画成横图，胶囊高 13pt，和旁边的图标一样大。
NSImage *lb_menubar_image(void) {
    CGFloat capH = 13, s = capH / kCapH, capW = kCapW * s;
    NSSize size = NSMakeSize(ceil(capW) + 2, 16);
    NSImage *img = [NSImage imageWithSize:size flipped:NO drawingHandler:^BOOL(NSRect r) {
        NSAffineTransform *t = [NSAffineTransform transform];
        [t translateXBy:(size.width - capW) / 2 - kCapX * s yBy:(size.height - capH) / 2 - kCapY * s];
        [t scaleBy:s];
        drawLogo(t, s, YES, 0, 0);
        return YES;
    }];
    img.template = YES;
    return img;
}

// 菜单栏图标带状态灯：圆点镂空 = 当前 App 没启用；绿 = 已启用；橙 = 已启用但读不到输入框（用 ⌃⌥W）。
// 彩色点不能用模板图，所以胶囊在绘制时按菜单栏当前的深浅色取 labelColor（浅色菜单栏黑、深色白）。
NSImage *lb_menubar_state_image(int state) {
    if (state == 0) return lb_menubar_image();
    CGFloat capH = 13, s = capH / kCapH, capW = kCapW * s;
    NSSize size = NSMakeSize(ceil(capW) + 2, 16);
    NSImage *img = [NSImage imageWithSize:size flipped:NO drawingHandler:^BOOL(NSRect r) {
        NSAffineTransform *t = [NSAffineTransform transform];
        [t translateXBy:(size.width - capW) / 2 - kCapX * s yBy:(size.height - capH) / 2 - kCapY * s];
        [t scaleBy:s];
        NSBezierPath *cap = [NSBezierPath bezierPathWithRoundedRect:NSMakeRect(kCapX, kCapY, kCapW, kCapH) xRadius:16 yRadius:16];
        NSBezierPath *hole = [NSBezierPath bezierPathWithOvalInRect:NSMakeRect(19 - 9.5, 32 - 9.5, 19, 19)];
        NSBezierPath *dot = [NSBezierPath bezierPathWithOvalInRect:NSMakeRect(19 - 7, 32 - 7, 14, 14)];
        NSBezierPath *line1 = [NSBezierPath bezierPathWithRoundedRect:NSMakeRect(31, 34, 22, 4.5) xRadius:2.25 yRadius:2.25];
        NSBezierPath *line2 = [NSBezierPath bezierPathWithRoundedRect:NSMakeRect(31, 25.5, 14, 4.5) xRadius:2.25 yRadius:2.25];
        for (NSBezierPath *p in @[cap, hole, dot, line1, line2]) [p transformUsingAffineTransform:t];
        [NSGraphicsContext saveGraphicsState];
        [[NSColor labelColor] setFill]; // 按菜单栏当前外观解析
        [cap fill];
        [[NSGraphicsContext currentContext] setCompositingOperation:NSCompositingOperationDestinationOut];
        [hole fill];
        [line1 fill];
        [[NSColor colorWithWhite:0 alpha:0.55] setFill];
        [line2 fill];
        [[NSGraphicsContext currentContext] setCompositingOperation:NSCompositingOperationSourceOver];
        [(state == 1 ? [NSColor systemGreenColor] : [NSColor systemOrangeColor]) setFill];
        [dot fill];
        [NSGraphicsContext restoreGraphicsState];
        return YES;
    }];
    img.template = NO;
    return img;
}

NSImage *lb_app_icon_image(CGFloat size) {
    return [NSImage imageWithSize:NSMakeSize(size, size) flipped:NO drawingHandler:^BOOL(NSRect r) {
        CGFloat k = size / 1024.0;
        // macOS 图标网格：824×824 的圆角方，圆角约 185；底色很淡的绿（上浅下深）
        NSRect tile = NSMakeRect(100 * k, 100 * k, 824 * k, 824 * k);
        NSBezierPath *bg = [NSBezierPath bezierPathWithRoundedRect:tile xRadius:185 * k yRadius:185 * k];
        [NSGraphicsContext saveGraphicsState];
        NSShadow *sh = [[NSShadow alloc] init];
        sh.shadowColor = [NSColor colorWithWhite:0 alpha:0.22];
        sh.shadowBlurRadius = 24 * k;
        sh.shadowOffset = NSMakeSize(0, -10 * k);
        [sh set];
        [[NSColor whiteColor] setFill];
        [bg fill];
        [NSGraphicsContext restoreGraphicsState];
        // 纯白底；白胶囊靠描边分出边界，再加一点很淡的投影
        CGFloat logo = 700 * k;
        NSRect lr = NSMakeRect(NSMidX(tile) - logo / 2, NSMidY(tile) - logo / 2, logo, logo);
        CGFloat s = logo / 64.0;
        NSAffineTransform *t = [NSAffineTransform transform];
        [t translateXBy:NSMidX(lr) - 32 * s yBy:NSMidY(lr) - 32 * s];
        [t scaleBy:s];
        [NSGraphicsContext saveGraphicsState];
        NSShadow *cs = [[NSShadow alloc] init];
        cs.shadowColor = [NSColor colorWithWhite:0 alpha:0.10];
        cs.shadowBlurRadius = 24 * k;
        cs.shadowOffset = NSMakeSize(0, -8 * k);
        [cs set];
        drawLogo(t, s, NO, 0.22, 1.1);
        [NSGraphicsContext restoreGraphicsState];
        return YES;
    }];
}
