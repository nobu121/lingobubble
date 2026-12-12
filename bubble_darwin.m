#import "bubble_darwin.h"
#import "logo_darwin.h"
#include <dlfcn.h>
#import <Cocoa/Cocoa.h>
#import <QuartzCore/QuartzCore.h>
#import <Carbon/Carbon.h>
#include "_cgo_export.h"

// ── 气泡窗口 ─────────────────────────────────────────────

// 不抢焦点的浮动面板：点它也不会让输入框所在的 App 失去焦点。
@interface LBPanel : NSPanel
@end
@implementation LBPanel
- (BOOL)canBecomeKeyWindow { return NO; }
- (BOOL)canBecomeMainWindow { return NO; }
@end

static LBPanel *gPanel;
static NSStackView *gStack;
static NSLayoutConstraint *gStackTop, *gStackBottom;
static NSView *gMainPill;
static NSView *gMark;                         // 主胶囊最前面 16pt：状态灯（logo 简化版），点赞时换成大拇指
static NSView *gLight;                        // 状态灯：带光环的圆点，空闲灰 / 请求中橙 / 有结果绿
static CAShapeLayer *gLightRing, *gLightCore;
static NSTextField *gMainLabel, *gHintLabel;
static NSView *gTyping;                      // 三个跳动的点
static NSLayoutConstraint *gTypingWidth;     // 显示跳点时给主胶囊撑出宽度
static NSImageView *gThumb;                   // 点赞时的大拇指（放在 logo 的位置）
static int gLastDot = -1;
static void playPraise(void);
static NSView *makeTypingDots(void);
static void startTyping(void);
#define MAX_ISSUE_PILLS 3
static NSView *gIssuePills[MAX_ISSUE_PILLS];
static NSTextField *gIssueLabels[MAX_ISSUE_PILLS];
static NSStatusItem *gStatusItem;
static NSMenuItem *gPauseItem, *gWarnItem, *gAppItem, *gTargetItem;
static NSMenuItem *gResetItem, *gCycleItem;
static NSMenu *gTargetMenu, *gModelMenu;
static NSMenuItem *gModelItem, *gSelItem;
static NSMenuItem *gDevHeader, *gInspectItem, *gInspectLogItem;
#define MAX_PILLS 4

// 上一次显示的内容：系统切换主题后用它重画（纠错胶囊是富文本，颜色在生成时就定了）。
static NSString *gLastText, *gLastIssues, *gLastHint;
static int gLastDotArg, gLastDim, gLastLoading;
static void renderBubble(NSString *t, NSString *is, NSString *h, int dot, int dim, int loading);
static NSMenuItem *gUsageToday, *gUsageMonth;
static NSMenuItem *gUpdateItem;

static BOOL gWantVisible;      // 最近一次是 show 还是 hide（动画进行中也以它为准）
static BOOL gHover;            // 鼠标是否在胶囊上
static CGFloat gOpacity = 0.95; // 用户设置的不透明度；悬停时临时变成 1

// 面板四周留给胶囊阴影的边距；面板本身透明、不拦鼠标，只有胶囊可见。
#define PANEL_MARGIN 8
#define MAIN_PILL_H 30
#define ISSUE_PILL_H 24

static NSColor *rgb(int hex, CGFloat a) {
    return [NSColor colorWithSRGBRed:((hex >> 16) & 0xff) / 255.0
                               green:((hex >> 8) & 0xff) / 255.0
                                blue:(hex & 0xff) / 255.0
                               alpha:a];
}

// ── 主题：跟随系统浅色 / 深色 ─────────────────────────────
// CALayer 的颜色不会随外观自动变，所以颜色都从这几个函数取，系统切换主题时 applyTheme() 统一重设。

static BOOL gDark;

static BOOL systemIsDark(void) {
    NSAppearanceName n = [NSApp.effectiveAppearance bestMatchFromAppearancesWithNames:@[NSAppearanceNameAqua, NSAppearanceNameDarkAqua]];
    return [n isEqualToString:NSAppearanceNameDarkAqua];
}

static NSColor *lbText(void)    { return gDark ? rgb(0xf5f5f7, 1) : rgb(0x1d1d1f, 1); }
static NSColor *lbGrey(void)    { return gDark ? rgb(0x98989d, 1) : rgb(0x8e8e93, 1); }
static NSColor *lbDict(void)    { return gDark ? rgb(0xaeaeb2, 1) : rgb(0x6e6e73, 1); }
static NSColor *lbPillBG(void) {
    return gDark ? rgb(0x2c2c2e, 0.97) : rgb(0xffffff, 0.98);
}
static NSColor *lbBorder(void) {
    return gDark ? rgb(0xffffff, 0.14) : rgb(0x000000, 0.10);
}
static float lbShadowOpacity(void) { return gDark ? 0.45f : 0.16f; }
static NSColor *lbIdleLight(void) { return gDark ? rgb(0x636366, 1) : rgb(0xaeaeb2, 1); }

static NSTextField *makeLabel(CGFloat size) {
    NSTextField *f = [NSTextField labelWithString:@""];
    f.font = [NSFont systemFontOfSize:size];
    f.textColor = lbText();
    f.maximumNumberOfLines = 1;
    f.lineBreakMode = NSLineBreakByTruncatingTail;
    f.translatesAutoresizingMaskIntoConstraints = NO;
    [f setContentCompressionResistancePriority:NSLayoutPriorityDefaultLow
                                forOrientation:NSLayoutConstraintOrientationHorizontal];
    return f;
}

// 白色胶囊：圆角 = 高度一半，细描边 + 轻阴影。
// 主胶囊的两套布局：单行（状态灯、文字、提示同一行居中）/ 多行（灯对齐第一行，提示挪到文字下方右对齐）
static NSArray<NSLayoutConstraint *> *gMainSingle, *gMainMulti;

static NSView *makePill(CGFloat height, NSTextField *label, NSView *dot, NSTextField *hint) {
    NSView *pill = [[NSView alloc] init];
    pill.wantsLayer = YES;
    pill.translatesAutoresizingMaskIntoConstraints = NO;
    CALayer *l = pill.layer;
    l.backgroundColor = lbPillBG().CGColor;
    l.cornerRadius = height / 2;
    l.borderWidth = 0.5;
    l.borderColor = lbBorder().CGColor;
    l.shadowColor = rgb(0x000000, 1).CGColor;
    l.shadowOpacity = lbShadowOpacity();
    l.shadowRadius = 5;
    l.shadowOffset = CGSizeMake(0, -1);
    l.masksToBounds = NO;

    [pill addSubview:label];
    CGFloat pad = height / 2;
    NSMutableArray *cs = [@[
        // 单行时就是 height 高的胶囊；多行（划词翻译）时随文字长高，圆角不变。
        [pill.heightAnchor constraintGreaterThanOrEqualToConstant:height],
        [label.topAnchor constraintGreaterThanOrEqualToAnchor:pill.topAnchor constant:6],
        [label.bottomAnchor constraintLessThanOrEqualToAnchor:pill.bottomAnchor constant:-6],
        [pill.widthAnchor constraintLessThanOrEqualToConstant:BUBBLE_W - 2 * PANEL_MARGIN],
    ] mutableCopy];
    if (dot) {
        [pill addSubview:dot];
        [cs addObjectsFromArray:@[
            [dot.widthAnchor constraintEqualToConstant:16],
            [dot.heightAnchor constraintEqualToConstant:16],
            [dot.leadingAnchor constraintEqualToAnchor:pill.leadingAnchor constant:pad - 5],
            [label.leadingAnchor constraintEqualToAnchor:dot.trailingAnchor constant:7],
        ]];
    } else {
        [cs addObject:[label.leadingAnchor constraintEqualToAnchor:pill.leadingAnchor constant:pad]];
    }
    if (hint && dot) {
        // 主胶囊：单行 / 多行两套，bubble_set_wrap 切换
        [pill addSubview:hint];
        [hint setContentCompressionResistancePriority:NSLayoutPriorityRequired
                                       forOrientation:NSLayoutConstraintOrientationHorizontal];
        [cs addObject:[hint.trailingAnchor constraintEqualToAnchor:pill.trailingAnchor constant:-pad]];
        gMainSingle = @[
            [label.centerYAnchor constraintEqualToAnchor:pill.centerYAnchor],
            [dot.centerYAnchor constraintEqualToAnchor:pill.centerYAnchor],
            [hint.centerYAnchor constraintEqualToAnchor:pill.centerYAnchor],
            [label.trailingAnchor constraintEqualToAnchor:hint.leadingAnchor constant:-8],
        ];
        gMainMulti = @[
            [label.topAnchor constraintEqualToAnchor:pill.topAnchor constant:8],
            [dot.centerYAnchor constraintEqualToAnchor:label.topAnchor constant:8.5], // 对齐第一行
            [label.trailingAnchor constraintEqualToAnchor:pill.trailingAnchor constant:-pad],
            [hint.topAnchor constraintEqualToAnchor:label.bottomAnchor constant:3],
            [pill.bottomAnchor constraintEqualToAnchor:hint.bottomAnchor constant:7],
        ];
        [cs addObjectsFromArray:gMainSingle];
    } else {
        [cs addObject:[label.centerYAnchor constraintEqualToAnchor:pill.centerYAnchor]];
        if (dot) [cs addObject:[dot.centerYAnchor constraintEqualToAnchor:pill.centerYAnchor]];
        [cs addObject:[label.trailingAnchor constraintEqualToAnchor:pill.trailingAnchor constant:-pad]];
    }
    [NSLayoutConstraint activateConstraints:cs];
    return pill;
}

// 根视图：拖动胶囊移动气泡，松手后把新位置交给 Go 记住。
@interface LBRootView : NSView
@end
@implementation LBRootView
- (BOOL)acceptsFirstMouse:(NSEvent *)event { return YES; }
// 胶囊里的文字标签会吞掉鼠标事件；点在面板任何地方都交给根视图处理拖动。
- (NSView *)hitTest:(NSPoint)point { return [super hitTest:point] ? self : nil; }
- (void)mouseDown:(NSEvent *)event {
    NSWindow *w = self.window;
    NSPoint start = [NSEvent mouseLocation];
    NSPoint origin = w.frame.origin;
    BOOL moved = NO;
    for (;;) {
        NSEvent *ev = [w nextEventMatchingMask:NSEventMaskLeftMouseDragged | NSEventMaskLeftMouseUp];
        if (ev.type == NSEventTypeLeftMouseUp) break;
        NSPoint p = [NSEvent mouseLocation];
        CGFloat dx = p.x - start.x, dy = p.y - start.y;
        if (!moved && hypot(dx, dy) < 8) continue; // 防手抖：点「采用」时手一抖不算拖（误拖会记下离谱的位置）
        moved = YES;
        [w setFrameOrigin:NSMakePoint(origin.x + dx, origin.y + dy)];
    }
    if (!moved) {
        // 单击：主胶囊 = 整句采用（0），纠错胶囊 = 只改那一处（1…3）。
        NSPoint p = [self convertPoint:[w convertPointFromScreen:[NSEvent mouseLocation]] fromView:nil];
        NSArray<NSView *> *pills = gStack.arrangedSubviews;
        for (NSUInteger i = 0; i < pills.count; i++) {
            NSView *v = pills[i];
            if (!v.hidden && NSPointInRect(p, [v convertRect:v.bounds toView:self])) {
                goBubbleClicked((int)i);
                break;
            }
        }
        return;
    }
    {
        NSRect f = w.frame;
        CGFloat primaryH = NSScreen.screens.firstObject.frame.size.height;
        goBubbleDragged((int)lround(f.origin.x), (int)lround(primaryH - f.origin.y - f.size.height));
    }
}
@end

static void fadeTo(CGFloat alpha, NSTimeInterval duration, void (^done)(void)) {
    [NSAnimationContext runAnimationGroup:^(NSAnimationContext *ctx) {
        ctx.duration = duration;
        ctx.timingFunction = [CAMediaTimingFunction functionWithName:kCAMediaTimingFunctionEaseOut];
        gPanel.animator.alphaValue = alpha;
    } completionHandler:done];
}

// 鼠标下的可见胶囊（面板其余部分是透明的，要让点击穿透）；没有返回 nil。
static NSView *pillUnderMouse(void) {
    NSView *root = gPanel.contentView;
    NSPoint p = [root convertPoint:[gPanel convertPointFromScreen:[NSEvent mouseLocation]] fromView:nil];
    for (NSView *v in gStack.arrangedSubviews) {
        if (!v.hidden && NSPointInRect(p, [v convertRect:v.bounds toView:root])) return v;
    }
    return nil;
}

// 这个胶囊点了有反应吗：主胶囊右侧有提示（⇥ 采用 / 点击复制…）时，纠错胶囊（带 →）总是。
static BOOL pillClickable(NSView *pill) {
    if (pill == gMainPill) return gHintLabel.stringValue.length > 0;
    for (int i = 0; i < MAX_ISSUE_PILLS; i++) {
        if (pill == gIssuePills[i]) return [gIssueLabels[i].attributedStringValue.string containsString:@"→"];
    }
    return NO;
}

static BOOL gHandCursor;
static NSTimer *gHoverTimer;
static void hoverTick(void);

static void startHoverTimer(void) {
    if (gHoverTimer) return;
    gHoverTimer = [NSTimer scheduledTimerWithTimeInterval:0.05 repeats:YES block:^(NSTimer *t) { hoverTick(); }];
    gHoverTimer.tolerance = 0.02; // 允许系统合并唤醒
}

static void stopHoverTimer(void) {
    [gHoverTimer invalidate];
    gHoverTimer = nil;
    if (gHandCursor) { [[NSCursor arrowCursor] set]; gHandCursor = NO; }
}

// 20Hz 检查鼠标：在胶囊上时接收鼠标（可拖动）并变成不透明，移开后恢复穿透和设置的透明度。
// 可点击的胶囊上把指针换成手形：语泡不是前台 App，系统的光标区域机制对它不生效，只能在这里一直设。
static void hoverTick(void) {
    if (!gWantVisible || !gPanel.visible) {
        if (gHandCursor) { [[NSCursor arrowCursor] set]; gHandCursor = NO; }
        return;
    }
    NSView *pill = pillUnderMouse();
    BOOL over = pill != nil;
    gPanel.ignoresMouseEvents = !over;
    if (over != gHover) {
        gHover = over;
        fadeTo(over ? 1.0 : gOpacity, 0.12, nil);
    }
    if (over && pillClickable(pill)) {
        [[NSCursor pointingHandCursor] set];
        gHandCursor = YES;
    } else if (gHandCursor) {
        [[NSCursor arrowCursor] set];
        gHandCursor = NO;
    }
}

static void buildPanel(void) {
    NSRect frame = NSMakeRect(0, 0, BUBBLE_W, BUBBLE_H);
    gPanel = [[LBPanel alloc] initWithContentRect:frame
                                        styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
                                          backing:NSBackingStoreBuffered
                                            defer:NO];
    gPanel.floatingPanel = YES;
    gPanel.becomesKeyOnlyIfNeeded = YES;
    gPanel.hidesOnDeactivate = NO;
    gPanel.level = NSStatusWindowLevel; // 盖过全屏 App 的普通窗口
    gPanel.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces |
                                NSWindowCollectionBehaviorFullScreenAuxiliary |
                                NSWindowCollectionBehaviorStationary |
                                NSWindowCollectionBehaviorIgnoresCycle;
    gPanel.opaque = NO;
    gPanel.backgroundColor = [NSColor clearColor];
    gPanel.hasShadow = NO; // 阴影画在胶囊上
    // 面板是透明的大矩形，默认点击穿透；鼠标移到胶囊上时才接收（见 hoverTick）。
    gPanel.ignoresMouseEvents = YES;
    gPanel.alphaValue = 0;
    // 不强制外观：跟随系统浅色 / 深色（颜色见 applyTheme）

    NSView *root = [[LBRootView alloc] initWithFrame:frame];
    gPanel.contentView = root;

    // 主胶囊最前面 16pt：logo 的简化版「带光环的绿点」，同时是状态灯；写得没问题时换成大拇指
    gMark = [[NSView alloc] init];
    gMark.wantsLayer = YES;
    gMark.translatesAutoresizingMaskIntoConstraints = NO;
    gLight = [[NSView alloc] initWithFrame:NSMakeRect(0, 0, 16, 16)];
    gLight.wantsLayer = YES;
    gLight.translatesAutoresizingMaskIntoConstraints = NO;
    gLightRing = [CAShapeLayer layer];
    gLightRing.frame = CGRectMake(0, 0, 16, 16);
    CGPathRef ring = CGPathCreateWithEllipseInRect(CGRectMake(8 - 6.2, 8 - 6.2, 12.4, 12.4), NULL);
    gLightRing.path = ring;
    CGPathRelease(ring);
    gLightRing.fillColor = NULL;
    gLightRing.lineWidth = 1.6;
    gLightCore = [CAShapeLayer layer];
    gLightCore.frame = CGRectMake(0, 0, 16, 16);
    CGPathRef core = CGPathCreateWithEllipseInRect(CGRectMake(8 - 3.6, 8 - 3.6, 7.2, 7.2), NULL);
    gLightCore.path = core;
    CGPathRelease(core);
    [gLight.layer addSublayer:gLightRing];
    [gLight.layer addSublayer:gLightCore];
    [gMark addSubview:gLight];
    [NSLayoutConstraint activateConstraints:@[
        [gLight.leadingAnchor constraintEqualToAnchor:gMark.leadingAnchor],
        [gLight.trailingAnchor constraintEqualToAnchor:gMark.trailingAnchor],
        [gLight.topAnchor constraintEqualToAnchor:gMark.topAnchor],
        [gLight.bottomAnchor constraintEqualToAnchor:gMark.bottomAnchor],
    ]];
    gMainLabel = makeLabel(13);
    gHintLabel = makeLabel(11);
    gHintLabel.textColor = lbGrey();
    gMainPill = makePill(MAIN_PILL_H, gMainLabel, gMark, gHintLabel);
    if (@available(macOS 11.0, *)) {
        NSImage *img = [NSImage imageWithSystemSymbolName:@"hand.thumbsup.fill" accessibilityDescription:@"写得没问题"];
        gThumb = [NSImageView imageViewWithImage:img ?: [[NSImage alloc] init]];
    } else {
        gThumb = [[NSImageView alloc] init];
    }
    gThumb.contentTintColor = rgb(0x0a84ff, 1);
    gThumb.imageScaling = NSImageScaleProportionallyUpOrDown;
    gThumb.translatesAutoresizingMaskIntoConstraints = NO;
    gThumb.hidden = YES;
    [gMark addSubview:gThumb];
    [NSLayoutConstraint activateConstraints:@[
        [gThumb.leadingAnchor constraintEqualToAnchor:gMark.leadingAnchor constant:0.5],
        [gThumb.trailingAnchor constraintEqualToAnchor:gMark.trailingAnchor constant:-0.5],
        [gThumb.topAnchor constraintEqualToAnchor:gMark.topAnchor constant:0.5],
        [gThumb.bottomAnchor constraintEqualToAnchor:gMark.bottomAnchor constant:-0.5],
    ]];

    gTyping = makeTypingDots();
    gTyping.hidden = YES;
    [gMainPill addSubview:gTyping];
    gTypingWidth = [gMainLabel.widthAnchor constraintGreaterThanOrEqualToConstant:26];
    [NSLayoutConstraint activateConstraints:@[
        [gTyping.leadingAnchor constraintEqualToAnchor:gMainLabel.leadingAnchor],
        [gTyping.centerYAnchor constraintEqualToAnchor:gMainPill.centerYAnchor],
    ]];

    gStack = [[NSStackView alloc] init];
    gStack.orientation = NSUserInterfaceLayoutOrientationVertical;
    gStack.alignment = NSLayoutAttributeLeading;
    gStack.spacing = 4;
    gStack.translatesAutoresizingMaskIntoConstraints = NO;
    [gStack addArrangedSubview:gMainPill];
    for (int i = 0; i < MAX_ISSUE_PILLS; i++) {
        gIssueLabels[i] = makeLabel(12);
        gIssuePills[i] = makePill(ISSUE_PILL_H, gIssueLabels[i], nil, nil);
        gIssuePills[i].hidden = YES;
        [gStack addArrangedSubview:gIssuePills[i]];
    }
    [root addSubview:gStack];

    // 气泡在输入框上方时胶囊贴面板底部（靠近输入框），在下方时贴顶部。
    gStackTop = [gStack.topAnchor constraintEqualToAnchor:root.topAnchor constant:PANEL_MARGIN];
    gStackBottom = [gStack.bottomAnchor constraintEqualToAnchor:root.bottomAnchor constant:-PANEL_MARGIN];
    [NSLayoutConstraint activateConstraints:@[
        [gStack.leadingAnchor constraintEqualToAnchor:root.leadingAnchor constant:PANEL_MARGIN],
        [gStack.trailingAnchor constraintLessThanOrEqualToAnchor:root.trailingAnchor constant:-PANEL_MARGIN],
        gStackBottom,
    ]];

    // 悬停检测的定时器只在气泡显示时运行（bubble_show 开、bubble_hide 停），待机时不唤醒
}

// 「正在输入」的三个点：依次起伏、明暗交替。用子 layer 而不是子 view，AppKit 不会重置它们的 transform。
static NSView *makeTypingDots(void) {
    NSView *v = [[NSView alloc] init];
    v.wantsLayer = YES;
    v.translatesAutoresizingMaskIntoConstraints = NO;
    CGFloat d = 6, gap = 4;
    for (int i = 0; i < 3; i++) {
        CALayer *dot = [CALayer layer];
        dot.frame = CGRectMake(i * (d + gap), 3, d, d);
        dot.cornerRadius = d / 2;
        dot.backgroundColor = lbGrey().CGColor;
        [v.layer addSublayer:dot];
    }
    [NSLayoutConstraint activateConstraints:@[
        [v.widthAnchor constraintEqualToConstant:3 * d + 2 * gap],
        [v.heightAnchor constraintEqualToConstant:12],
    ]];
    return v;
}

// 每次显示跳点时重新挂动画：窗口隐藏期间 layer 动画可能被系统回收。
static void startTyping(void) {
    CFTimeInterval now = CACurrentMediaTime();
    NSArray<CALayer *> *dots = gTyping.layer.sublayers;
    for (NSUInteger i = 0; i < dots.count; i++) {
        CAKeyframeAnimation *up = [CAKeyframeAnimation animationWithKeyPath:@"transform.translation.y"];
        up.values = @[@0, @2.5, @0, @0];
        up.keyTimes = @[@0, @0.25, @0.5, @1];
        CAKeyframeAnimation *fade = [CAKeyframeAnimation animationWithKeyPath:@"opacity"];
        fade.values = @[@0.35, @1, @0.35, @0.35];
        fade.keyTimes = up.keyTimes;
        CAAnimationGroup *g = [CAAnimationGroup animation];
        g.animations = @[up, fade];
        g.duration = 1.1;
        g.repeatCount = HUGE_VALF;
        g.beginTime = now + i * 0.16;
        g.fillMode = kCAFillModeBackwards;
        g.removedOnCompletion = NO;
        [dots[i] removeAnimationForKey:@"typing"];
        [dots[i] addAnimation:g forKey:@"typing"];
    }
}

// ── 点赞动画 ─────────────────────
//   胶囊弹出：0.52s，scale .2 → 1.18 → 1，同时淡入、从下方 6pt 升起
//   大拇指摆动：延迟 .18s，0.6s，转 -18°（放大 1.15）→ 10° → 0
//   火花：延迟 .12s，0.55s，5 个 4pt 彩点从大拇指向外散开并淡出

// 以图层中心为原点做变换（NSView 的图层锚点在左下角）。
static NSValue *aroundCenter(CALayer *l, CATransform3D t) {
    CGFloat dx = (0.5 - l.anchorPoint.x) * l.bounds.size.width;
    CGFloat dy = (0.5 - l.anchorPoint.y) * l.bounds.size.height;
    CATransform3D m = CATransform3DConcat(CATransform3DMakeTranslation(-dx, -dy, 0), t);
    m = CATransform3DConcat(m, CATransform3DMakeTranslation(dx, dy, 0));
    return [NSValue valueWithCATransform3D:m];
}

static CATransform3D scaleRot(CGFloat s, CGFloat degrees) {
    return CATransform3DRotate(CATransform3DMakeScale(s, s, 1), degrees * M_PI / 180, 0, 0, 1);
}

static void playPraise(void) {
    if (NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion) return;
    CFTimeInterval now = CACurrentMediaTime();
    CALayer *pill = gMainPill.layer, *thumb = gMark.layer;

    // 胶囊弹出
    CAKeyframeAnimation *pop = [CAKeyframeAnimation animationWithKeyPath:@"transform"];
    CATransform3D low = CATransform3DConcat(CATransform3DMakeScale(.2, .2, 1), CATransform3DMakeTranslation(0, -6, 0));
    pop.values = @[aroundCenter(pill, low), aroundCenter(pill, scaleRot(1.18, 0)), aroundCenter(pill, CATransform3DIdentity)];
    pop.keyTimes = @[@0, @0.6, @1];
    pop.timingFunctions = @[[CAMediaTimingFunction functionWithName:kCAMediaTimingFunctionEaseOut],
                            [CAMediaTimingFunction functionWithName:kCAMediaTimingFunctionEaseInEaseOut]];
    CAKeyframeAnimation *popFade = [CAKeyframeAnimation animationWithKeyPath:@"opacity"];
    popFade.values = @[@0, @1, @1];
    popFade.keyTimes = pop.keyTimes;
    CAAnimationGroup *pg = [CAAnimationGroup animation];
    pg.animations = @[pop, popFade];
    pg.duration = 0.52;
    [pill addAnimation:pg forKey:@"praise-pop"];

    // 大拇指摆动（CSS 的 -18° 是逆时针，图层坐标 y 朝上，逆时针为正）
    CAKeyframeAnimation *wig = [CAKeyframeAnimation animationWithKeyPath:@"transform"];
    wig.values = @[aroundCenter(thumb, CATransform3DIdentity), aroundCenter(thumb, scaleRot(1.15, 18)),
                   aroundCenter(thumb, scaleRot(1, -10)), aroundCenter(thumb, CATransform3DIdentity)];
    wig.keyTimes = @[@0, @0.3, @0.6, @1];
    wig.duration = 0.6;
    wig.beginTime = now + 0.18;
    wig.fillMode = kCAFillModeBackwards;
    wig.timingFunction = [CAMediaTimingFunction functionWithName:kCAMediaTimingFunctionEaseOut];
    [thumb addAnimation:wig forKey:@"praise-wiggle"];

    // 火花：从大拇指中心（换算到胶囊坐标）向外散开
    NSPoint c = [gMainPill convertPoint:NSMakePoint(NSMidX(gMark.bounds), NSMidY(gMark.bounds)) fromView:gMark];
    int colors[5] = {0xf5a623, 0x0a84ff, 0xe27a5b, 0xf5a623, 0x0a84ff};
    CGFloat offs[5][2] = {{-16, 14}, {16, 14}, {-18, -6}, {18, -6}, {0, 20}}; // CSS 的 dy 取反（向上为正）
    NSMutableArray<CALayer *> *sparks = [NSMutableArray array];
    [CATransaction begin];
    [CATransaction setCompletionBlock:^{
        for (CALayer *l in sparks) [l removeFromSuperlayer];
    }];
    for (int i = 0; i < 5; i++) {
        CALayer *s = [CALayer layer];
        s.bounds = CGRectMake(0, 0, 4, 4);
        s.cornerRadius = 2;
        s.backgroundColor = rgb(colors[i], 1).CGColor;
        s.position = c;
        s.opacity = 0;
        [pill addSublayer:s];
        [sparks addObject:s];

        CABasicAnimation *move = [CABasicAnimation animationWithKeyPath:@"position"];
        move.fromValue = [NSValue valueWithPoint:c];
        move.toValue = [NSValue valueWithPoint:NSMakePoint(c.x + offs[i][0], c.y + offs[i][1])];
        CABasicAnimation *grow = [CABasicAnimation animationWithKeyPath:@"transform.scale"];
        grow.fromValue = @0.4;
        grow.toValue = @1;
        CAKeyframeAnimation *fade = [CAKeyframeAnimation animationWithKeyPath:@"opacity"];
        fade.values = @[@0, @1, @0];
        fade.keyTimes = @[@0, @0.3, @1];
        CAAnimationGroup *g = [CAAnimationGroup animation];
        g.animations = @[move, grow, fade];
        g.duration = 0.55;
        g.beginTime = now + 0.12;
        g.fillMode = kCAFillModeBackwards;
        g.timingFunction = [CAMediaTimingFunction functionWithName:kCAMediaTimingFunctionEaseOut];
        [s addAnimation:g forKey:@"spark"];
    }
    [CATransaction commit];
}

// 一条纠错的富文本：原文（灰、删除线）→ 建议（加粗）  原因（灰）
static NSAttributedString *issueText(NSString *orig, NSString *sugg, NSString *reason) {
    NSMutableAttributedString *s = [[NSMutableAttributedString alloc] init];
    NSFont *f = [NSFont systemFontOfSize:12];
    NSColor *grey = lbGrey();
    [s appendAttributedString:[[NSAttributedString alloc] initWithString:orig attributes:@{
        NSFontAttributeName: f, NSForegroundColorAttributeName: grey,
        NSStrikethroughStyleAttributeName: @(NSUnderlineStyleSingle)}]];
    [s appendAttributedString:[[NSAttributedString alloc] initWithString:@"  →  " attributes:@{
        NSFontAttributeName: f, NSForegroundColorAttributeName: rgb(0xff9500, 1)}]];
    [s appendAttributedString:[[NSAttributedString alloc] initWithString:sugg attributes:@{
        NSFontAttributeName: [NSFont systemFontOfSize:12 weight:NSFontWeightSemibold],
        NSForegroundColorAttributeName: lbText()}]];
    if (reason.length) {
        [s appendAttributedString:[[NSAttributedString alloc] initWithString:[@"   " stringByAppendingString:reason] attributes:@{
            NSFontAttributeName: [NSFont systemFontOfSize:11], NSForegroundColorAttributeName: grey}]];
    }
    return s;
}

// ── 菜单栏图标 ───────────────────────────────────────────

@interface LBMenuTarget : NSObject <NSMenuDelegate>
@end
@implementation LBMenuTarget
- (void)togglePause:(NSMenuItem *)item {
    BOOL paused = item.state != NSControlStateValueOn;
    item.state = paused ? NSControlStateValueOn : NSControlStateValueOff;
    goSetPaused(paused ? 1 : 0);
}
- (void)openSettings:(id)sender { goWarningClicked(); }
- (void)toggleApp:(id)sender { goToggleCurrentApp(); }
- (void)setupModel:(id)sender { goSetupModel(); }
- (void)showSettings:(id)sender { goOpenSettings(); }
- (void)toggleSelection:(id)sender { goToggleSelection(); }

- (void)checkUpdate:(id)sender { goUpdateClicked(); }
- (void)cycleTarget:(id)sender { goCycleTarget(); }
- (void)resetPosition:(id)sender { goResetPosition(); }
- (void)setTarget:(NSMenuItem *)item { goSetTarget((int)item.tag); }
- (void)setModel:(NSMenuItem *)item { goSetModel((int)(item.tag / 1000), (int)(item.tag % 1000)); }
- (void)inspect:(id)sender { goInspect(); } // 开发版才有检查器，见 inspector_dev.go
- (void)openInspectLog:(id)sender {
    NSString *p = [NSHomeDirectory() stringByAppendingPathComponent:@"Library/Logs/LingoBubble-inspect.txt"];
    if (![[NSFileManager defaultManager] fileExistsAtPath:p]) [@"" writeToFile:p atomically:YES encoding:NSUTF8StringEncoding error:nil];
    [[NSWorkspace sharedWorkspace] openURL:[NSURL fileURLWithPath:p]];
}
- (void)quit:(id)sender { [NSApp terminate:nil]; }
- (void)noop:(id)sender {}
- (void)menuWillOpen:(NSMenu *)menu { goMenuWillOpen(); }
@end

static LBMenuTarget *gTarget;

// ── 全局快捷键 ───────────────────────────────────────────
// 注册哪些键、按下后做什么都由 Go 决定（见 hotkey.go / main.go），这里只按编号转发。

#define HOTKEY_MAX 16
static EventHotKeyRef gHotRefs[HOTKEY_MAX];

static OSStatus onHotKey(EventHandlerCallRef next, EventRef ev, void *ud) {
    EventHotKeyID hid = {0, 0};
    GetEventParameter(ev, kEventParamDirectObject, typeEventHotKeyID, NULL, sizeof(hid), NULL, &hid);
    goHotKey((int)hid.id);
    return noErr;
}

static void installHotKeyHandler(void) {
    EventTypeSpec spec = {kEventClassKeyboard, kEventHotKeyPressed};
    InstallApplicationEventHandler(&onHotKey, 1, &spec, NULL, NULL);
}

static void runOnMainSync(dispatch_block_t b) {
    if ([NSThread isMainThread]) b();
    else dispatch_sync(dispatch_get_main_queue(), b);
}

int hotkey_register(int id, unsigned keycode, unsigned mods) {
    if (id <= 0 || id >= HOTKEY_MAX) return -1;
    __block OSStatus st = noErr;
    runOnMainSync(^{
        if (gHotRefs[id]) { UnregisterEventHotKey(gHotRefs[id]); gHotRefs[id] = NULL; }
        EventHotKeyID hid = {'LBhk', (UInt32)id};
        st = RegisterEventHotKey(keycode, mods, hid, GetApplicationEventTarget(), 0, &gHotRefs[id]);
        if (st != noErr) gHotRefs[id] = NULL;
    });
    return (int)st;
}

void hotkey_unregister(int id) {
    if (id <= 0 || id >= HOTKEY_MAX) return;
    runOnMainSync(^{
        if (gHotRefs[id]) { UnregisterEventHotKey(gHotRefs[id]); gHotRefs[id] = NULL; }
    });
}

// ── 划词：全局鼠标 / 键盘监听 ──────────────────────────────
// 全局监听收不到本 App 窗口上的事件，所以点在气泡上不会被当成「点了别处」。

static NSPoint gDownPt;

static NSPoint toAX(NSPoint p) {
    CGFloat primaryH = NSScreen.screens.firstObject.frame.size.height;
    return NSMakePoint(p.x, primaryH - p.y);
}

static void installMouseMonitors(void) {
    [NSEvent addGlobalMonitorForEventsMatchingMask:NSEventMaskLeftMouseDown handler:^(NSEvent *e) {
        gDownPt = [NSEvent mouseLocation];
        goMouseDown();
    }];
    [NSEvent addGlobalMonitorForEventsMatchingMask:NSEventMaskLeftMouseUp handler:^(NSEvent *e) {
        NSPoint p = [NSEvent mouseLocation];
        BOOL dragged = hypot(p.x - gDownPt.x, p.y - gDownPt.y) > 4;
        NSPoint ax = toAX(p);
        goMouseUp((int)lround(ax.x), (int)lround(ax.y), (int)e.clickCount, dragged ? 1 : 0);
    }];
    [NSEvent addGlobalMonitorForEventsMatchingMask:NSEventMaskKeyDown handler:^(NSEvent *e) {
        goKeyDown();
    }];
}

void mouse_location(double *x, double *y) {
    NSPoint ax = toAX([NSEvent mouseLocation]);
    *x = ax.x;
    *y = ax.y;
}

static NSEventModifierFlags menuMods(unsigned carbon) {
    NSEventModifierFlags f = 0;
    if (carbon & cmdKey) f |= NSEventModifierFlagCommand;
    if (carbon & shiftKey) f |= NSEventModifierFlagShift;
    if (carbon & optionKey) f |= NSEventModifierFlagOption;
    if (carbon & controlKey) f |= NSEventModifierFlagControl;
    return f;
}

// 分组小标题：macOS 14 起用系统的 section header，更早的系统用灰色小字代替。
static NSMenuItem *sectionHeader(NSString *title) {
    if (@available(macOS 14.0, *)) {
        return [NSMenuItem sectionHeaderWithTitle:title];
    }
    NSMenuItem *it = [[NSMenuItem alloc] initWithTitle:title action:nil keyEquivalent:@""];
    it.enabled = NO;
    it.attributedTitle = [[NSAttributedString alloc] initWithString:title attributes:@{
        NSFontAttributeName: [NSFont systemFontOfSize:11 weight:NSFontWeightSemibold],
        NSForegroundColorAttributeName: [NSColor secondaryLabelColor]}];
    return it;
}

static NSMenuItem *menuItem(NSString *title, SEL action, NSString *key) {
    NSMenuItem *it = [[NSMenuItem alloc] initWithTitle:title action:action keyEquivalent:key ?: @""];
    it.target = gTarget;
    return it;
}

// 菜单只放常用的：当前 App、目标语、模型、用量、暂停、设置、更新、退出；其余设置都在设置页（菜单「设置…」）。
static void buildStatusItem(void) {
    gTarget = [[LBMenuTarget alloc] init];
    gStatusItem = [[NSStatusBar systemStatusBar] statusItemWithLength:NSVariableStatusItemLength];
    // 菜单栏：logo 的单色模板图（泡泡镂空），跟随菜单栏深浅色
    NSImage *icon = lb_menubar_image();
    icon.accessibilityDescription = @"语泡";
    gStatusItem.button.image = icon;

    NSMenu *menu = [[NSMenu alloc] init];
    menu.delegate = gTarget;

    // 提示（缺权限 / 缺 Key / 配置有误），平时隐藏
    gWarnItem = menuItem(@"", @selector(openSettings:), nil);
    gWarnItem.hidden = YES;
    [menu addItem:gWarnItem];

    // ── 当前 App：还没点过输入框时整组隐藏
    // 菜单上的快捷键只做显示，真正生效的是全局快捷键（app_set_menu_shortcuts 设置）
    gAppItem = menuItem(@"", @selector(toggleApp:), nil);
    gAppItem.hidden = YES;
    [menu addItem:gAppItem];
    gResetItem = menuItem(@"恢复气泡默认位置", @selector(resetPosition:), nil);
    gResetItem.hidden = YES;
    [menu addItem:gResetItem];



    // ── 目标语、模型：常切换的两项；其余设置在设置页
    [menu addItem:[NSMenuItem separatorItem]];
    gTargetItem = menuItem(@"目标语", nil, nil);
    gTargetMenu = [[NSMenu alloc] init];
    gTargetItem.submenu = gTargetMenu;
    [menu addItem:gTargetItem];
    gModelItem = menuItem(@"模型", nil, nil);
    gModelMenu = [[NSMenu alloc] init];
    gModelItem.submenu = gModelMenu;
    [menu addItem:gModelItem];
    // 划词翻译：勾上 = 选中文字后显示翻译按钮（「外语直接翻译」在设置页选）
    gSelItem = menuItem(@"划词翻译", @selector(toggleSelection:), nil);
    [menu addItem:gSelItem];


    // ── 用量：两行只读文字，打开菜单时由 Go 刷新
    [menu addItem:[NSMenuItem separatorItem]];
    gUsageToday = menuItem(@"今天：还没有请求", nil, nil);
    gUsageMonth = menuItem(@"本月：还没有请求", nil, nil);
    // 只展示：给一个什么都不做的动作，让它保持可用状态（不可用的项会被画得很淡）
    gUsageToday.action = gUsageMonth.action = @selector(noop:);
    [menu addItem:gUsageToday];
    [menu addItem:gUsageMonth];

    // ── 调试：只在开发版显示（app_set_dev_menu）
    gDevHeader = sectionHeader(@"调试（开发版）");
    gInspectItem = menuItem(@"检查鼠标下的元素", @selector(inspect:), nil);
    gInspectLogItem = menuItem(@"打开检查记录", @selector(openInspectLog:), nil);
    for (NSMenuItem *it in @[gDevHeader, gInspectItem, gInspectLogItem]) {
        it.hidden = YES;
        [menu addItem:it];
    }

    [menu addItem:[NSMenuItem separatorItem]];
    gPauseItem = menuItem(@"暂停", @selector(togglePause:), nil);
    [menu addItem:gPauseItem];

    [menu addItem:menuItem(@"设置…", @selector(showSettings:), @",")];
    gUpdateItem = menuItem(@"检查更新…", @selector(checkUpdate:), nil);
    [menu addItem:gUpdateItem];

    [menu addItem:[NSMenuItem separatorItem]];
    [menu addItem:menuItem(@"退出语泡", @selector(quit:), @"q")];
    gStatusItem.menu = menu;
}

// ── 对外接口 ─────────────────────────────────────────────

static void onMain(dispatch_block_t b) {
    if ([NSThread isMainThread]) b();
    else dispatch_async(dispatch_get_main_queue(), b);
}

static NSString *str(const char *s) {
    return s ? [NSString stringWithUTF8String:s] ?: @"" : @"";
}

// applyTheme：系统切换浅色 / 深色后重设所有图层颜色，再用上次的内容重画一遍。
static void applyTheme(void) {
    gDark = systemIsDark();
    NSMutableArray<NSView *> *pills = [NSMutableArray arrayWithObject:gMainPill];
    for (int i = 0; i < MAX_ISSUE_PILLS; i++) [pills addObject:gIssuePills[i]];
    for (NSView *p in pills) {
        p.layer.backgroundColor = lbPillBG().CGColor;
        p.layer.borderColor = lbBorder().CGColor;
        p.layer.shadowOpacity = lbShadowOpacity();
    }
    gHintLabel.textColor = lbGrey();
    for (CALayer *d in gTyping.layer.sublayers) d.backgroundColor = lbGrey().CGColor;
    for (int i = 0; i < MAX_ISSUE_PILLS; i++) gIssueLabels[i].textColor = lbText();
    if (gLastText) renderBubble(gLastText, gLastIssues, gLastHint, gLastDotArg, gLastDim, gLastLoading);
}

static void observeTheme(void) {
    // 系统切换外观（包括「自动」在日落时切）会发这个分布式通知；外观值稍后才更新，等一下再读。
    [[NSDistributedNotificationCenter defaultCenter] addObserverForName:@"AppleInterfaceThemeChangedNotification"
                                                                 object:nil
                                                                  queue:[NSOperationQueue mainQueue]
                                                             usingBlock:^(NSNotification *n) {
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(0.15 * NSEC_PER_SEC)), dispatch_get_main_queue(), ^{
            applyTheme();
        });
    }];
}

// 允许后台 App 设置鼠标指针：语泡总在后台（前台是用户在用的 App），系统默认会忽略它设的指针，
// 胶囊上的手形指针、输入框顶栏的抓手都不生效。这是私有接口（CGS「SetsCursorInBackground」，
// Hammerspoon 等工具也在用），运行时查找，找不到就跳过；上架 Mac App Store 时要去掉。
static void allowCursorInBackground(void) {
    typedef int (*DefaultConnFn)(void);
    typedef int (*SetPropFn)(int, int, CFStringRef, CFTypeRef);
    DefaultConnFn conn = (DefaultConnFn)dlsym(RTLD_DEFAULT, "_CGSDefaultConnection");
    SetPropFn setProp = (SetPropFn)dlsym(RTLD_DEFAULT, "CGSSetConnectionProperty");
    if (!conn || !setProp) return;
    int cid = conn();
    setProp(cid, cid, CFSTR("SetsCursorInBackground"), kCFBooleanTrue);
}

void app_init(void) {
    [NSApplication sharedApplication];
    // 不进 Dock、不抢前台；用 go run 直接跑（没有 Info.plist）时也生效。
    [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
    allowCursorInBackground();
    gDark = systemIsDark(); // 建胶囊前先定好深浅，初始颜色就对
    buildPanel();
    buildStatusItem();
    installHotKeyHandler();
    installMouseMonitors();
    observeTheme();
}

void app_run(void) {
    [NSApp run];
}

void app_set_warning(const char *tip) {
    NSString *t = tip ? str(tip) : nil;
    onMain(^{
        gWarnItem.title = t ?: @"";
        gWarnItem.hidden = (t == nil);
        gStatusItem.button.appearsDisabled = (t != nil);
    });
}

static int gMenubarState = -1;

void app_set_current_app(const char *name, int enabled, int readable) {
    NSString *n = name ? str(name) : nil;
    onMain(^{
        // 菜单栏图标的圆点：没启用镂空、已启用绿、已启用但读不到输入框橙
        int state = (n && enabled) ? (readable ? 1 : 2) : 0;
        if (state != gMenubarState) {
            gMenubarState = state;
            NSImage *img = lb_menubar_state_image(state);
            img.accessibilityDescription = @"语泡";
            gStatusItem.button.image = img;
        }
        gAppItem.hidden = (n == nil);
        if (n == nil) gResetItem.hidden = YES;
        if (n) {
            gAppItem.title = [NSString stringWithFormat:@"在「%@」里启用", n];
            gAppItem.state = enabled ? NSControlStateValueOn : NSControlStateValueOff;
        }
    });
}

void app_set_menu_shortcuts(const char *toggleChar, unsigned toggleMods, const char *cycleChar, unsigned cycleMods) {
    NSString *tc = str(toggleChar), *cc = str(cycleChar);
    onMain(^{
        gAppItem.keyEquivalent = tc;
        gAppItem.keyEquivalentModifierMask = menuMods(toggleMods);
        gCycleItem.keyEquivalent = cc;
        gCycleItem.keyEquivalentModifierMask = menuMods(cycleMods);
    });
}


// 用量两行只是展示：保持可用状态（不可用的菜单项系统会画得很淡），用「次要文字」色和可操作的项区分。
// 「划词翻译」的勾。
void app_set_selection_on(int on) {
    onMain(^{ gSelItem.state = on ? NSControlStateValueOn : NSControlStateValueOff; });
}

// 「恢复气泡默认位置」只在当前 App 拖过气泡时显示（打开菜单时由 Go 设置）。
void app_set_reset_visible(int on) {
    onMain(^{ gResetItem.hidden = !on || gAppItem.hidden; });
}

void app_set_usage(const char *today, const char *month) {
    NSString *t = str(today), *m = str(month);
    onMain(^{
        NSDictionary *attr = @{NSFontAttributeName: [NSFont menuFontOfSize:0],
                               NSForegroundColorAttributeName: [NSColor secondaryLabelColor]};
        gUsageToday.attributedTitle = [[NSAttributedString alloc] initWithString:t attributes:attr];
        gUsageMonth.attributedTitle = [[NSAttributedString alloc] initWithString:m attributes:attr];
    });
}

// 主胶囊最多显示几行：输入纠错 1 行，划词翻译放开到多行。
// lines == 1：单行布局；> 1：多行布局（最多 12 行，以实际排版为准，不按估算截断）。
void bubble_set_wrap(int lines) {
    onMain(^{
        BOOL multi = lines > 1;
        gMainLabel.maximumNumberOfLines = multi ? 12 : 1;
        gMainLabel.cell.wraps = multi;
        gMainLabel.cell.truncatesLastVisibleLine = YES;
        gMainLabel.lineBreakMode = multi ? NSLineBreakByWordWrapping : NSLineBreakByTruncatingTail;
        // 多行时提示挪到下方，文字可以用满宽度：面板 − 边距 − 左右内边距 − 状态灯
        gMainLabel.preferredMaxLayoutWidth = multi ? BUBBLE_W - 2 * PANEL_MARGIN - 2 * (MAIN_PILL_H / 2) - 16 - 7 + 5 : 0;
        if (multi) {
            [NSLayoutConstraint deactivateConstraints:gMainSingle];
            [NSLayoutConstraint activateConstraints:gMainMulti];
        } else {
            [NSLayoutConstraint deactivateConstraints:gMainMulti];
            [NSLayoutConstraint activateConstraints:gMainSingle];
        }
        gMainPill.layer.cornerRadius = multi ? 14 : MAIN_PILL_H / 2;
    });
}

// 配置说明：App 包 Resources 里的「配置说明.html」，用默认浏览器打开。
// go run（没有 App 包）时退回仓库里的那份。
void app_open_guide(void) {
    onMain(^{
        NSString *p = [[NSBundle mainBundle] pathForResource:@"配置说明" ofType:@"html"];
        if (!p) {
            NSString *dev = [[[NSFileManager defaultManager] currentDirectoryPath]
                stringByAppendingPathComponent:@"build/darwin/配置说明.html"];
            if ([[NSFileManager defaultManager] fileExistsAtPath:dev]) p = dev;
        }
        if (p) [[NSWorkspace sharedWorkspace] openURL:[NSURL fileURLWithPath:p]];
    });
}

// 「检查更新…」/「更新到 x.y.z…」；enabled = 0 时变灰（正在检查或下载）。tip 是悬停说明（当前版本、更新内容）。
void app_set_update_item(const char *title, int enabled, const char *tip) {
    NSString *t = str(title), *tt = str(tip);
    onMain(^{
        gUpdateItem.title = t;
        gUpdateItem.action = enabled ? @selector(checkUpdate:) : nil;
        gUpdateItem.toolTip = tt;
    });
}

void app_set_dev_menu(int on, const char *key, unsigned mods) {
    NSString *k = str(key);
    onMain(^{
        gDevHeader.hidden = gInspectItem.hidden = gInspectLogItem.hidden = !on;
        gInspectItem.keyEquivalent = k;
        gInspectItem.keyEquivalentModifierMask = menuMods(mods);
    });
}

// 模型菜单：模型 ▸ 供应商 ▸ 具体模型。spec 每行一个供应商：「供应商\t模型1\t模型2…」；
// curP / curM 是当前用的供应商和模型下标。顶上那一项显示「供应商 · 模型」。
void app_set_profiles(const char *spec, int curP, int curM) {
    NSString *all = str(spec);
    onMain(^{
        [gModelMenu removeAllItems];
        NSArray<NSString *> *lines = all.length ? [all componentsSeparatedByString:@"\n"] : @[];
        NSString *title = @"模型";
        for (NSInteger i = 0; i < (NSInteger)lines.count; i++) {
            NSArray<NSString *> *f = [lines[i] componentsSeparatedByString:@"\t"];
            if (f.count == 0) continue;
            NSMenuItem *prov = menuItem(f[0], nil, nil);
            prov.state = i == curP ? NSControlStateValueOn : NSControlStateValueOff;
            NSMenu *sub = [[NSMenu alloc] init];
            for (NSInteger j = 1; j < (NSInteger)f.count; j++) {
                NSMenuItem *m = menuItem(f[j], @selector(setModel:), nil);
                m.tag = i * 1000 + (j - 1);
                m.state = (i == curP && j - 1 == curM) ? NSControlStateValueOn : NSControlStateValueOff;
                [sub addItem:m];
                if (i == curP && j - 1 == curM) title = [NSString stringWithFormat:@"模型：%@ · %@", f[0], f[j]];
            }
            prov.submenu = sub;
            [gModelMenu addItem:prov];
        }
        if (lines.count == 0) {
            // 默认不带供应商：「模型」一项直接变成按钮，点了打开配置说明和配置文件
            gModelItem.submenu = nil;
            gModelItem.target = gTarget;
            gModelItem.action = @selector(setupModel:);
            gModelItem.title = @"配置模型…";
            return;
        }
        // 设子菜单时系统会把 action 设成「展开子菜单」；同一个子菜单再设一次是空操作，
        // 所以只在从「配置模型…」切回来时清掉 action 再挂，不然 action 被清空后不恢复，整行变灰。
        if (gModelItem.submenu != gModelMenu) {
            gModelItem.action = nil;
            gModelItem.submenu = gModelMenu;
        }
        gModelItem.title = title;
    });
}

void app_set_target_label(const char *label) {
    NSString *l = str(label);
    onMain(^{ gTargetItem.title = [NSString stringWithFormat:@"目标语：%@", l]; });
}

// 目标语子菜单：labels 用换行分隔，current 是当前那一个；最后一项是轮换（显示快捷键）。
void app_set_targets(const char *labels, int current) {
    NSString *all = str(labels);
    onMain(^{
        NSString *cycleKey = gCycleItem.keyEquivalent ?: @"";
        NSEventModifierFlags cycleMods = gCycleItem.keyEquivalentModifierMask;
        [gTargetMenu removeAllItems];
        NSArray<NSString *> *names = all.length ? [all componentsSeparatedByString:@"\n"] : @[];
        for (NSInteger i = 0; i < (NSInteger)names.count; i++) {
            NSMenuItem *it = menuItem(names[i], @selector(setTarget:), nil);
            it.tag = i;
            it.state = i == current ? NSControlStateValueOn : NSControlStateValueOff;
            [gTargetMenu addItem:it];
        }
        [gTargetMenu addItem:[NSMenuItem separatorItem]];
        gCycleItem = menuItem(names.count > 1 ? @"轮换到下一个" : @"在配置的 targets 里加语言才能轮换",
                              names.count > 1 ? @selector(cycleTarget:) : nil, nil);
        gCycleItem.keyEquivalent = cycleKey;
        gCycleItem.keyEquivalentModifierMask = cycleMods;
        [gTargetMenu addItem:gCycleItem];
    });
}

void bubble_set_opacity(double v) {
    onMain(^{
        gOpacity = v;
        if (gWantVisible && !gHover) fadeTo(v, 0.12, nil);
    });
}

void bubble_set(const char *text, const char *issues, const char *hint, int dot, int dim, int loading) {
    // 字符串必须在这里同步拷出来：调用方返回后就会释放 C 字符串。
    NSString *t = str(text), *is = str(issues), *h = str(hint);
    onMain(^{
        gLastText = t; gLastIssues = is; gLastHint = h;
        gLastDotArg = dot; gLastDim = dim; gLastLoading = loading;
        renderBubble(t, is, h, dot, dim, loading);
    });
}

static void renderBubble(NSString *t, NSString *is, NSString *h, int dot, int dim, int loading) {
    {
        gMainLabel.stringValue = loading ? @"" : t;
        if (loading && gTyping.hidden) startTyping();
        gTyping.hidden = !loading;
        gTypingWidth.active = loading != 0;
        gHintLabel.stringValue = h;
        gMainLabel.textColor = dim ? lbGrey() : lbText();
        // 状态灯（logo 简化版）：空闲灰、请求中橙、有结果绿；写得没问题时换成大拇指并放点赞动画。
        BOOL praise = dot == BUBBLE_DOT_PRAISE;
        gThumb.hidden = !praise;
        gLight.hidden = praise;
        NSColor *c = dot == BUBBLE_DOT_READY ? rgb(0x34c759, 1)
                   : dot == BUBBLE_DOT_WAIT  ? rgb(0xff9500, 1)
                                             : lbIdleLight();
        [CATransaction begin];
        [CATransaction setAnimationDuration:0.2]; // 换颜色时淡淡过渡
        gLightCore.fillColor = c.CGColor;
        gLightRing.strokeColor = [c colorWithAlphaComponent:0.35].CGColor;
        [CATransaction commit];
        BOOL startPraise = praise && gLastDot != BUBBLE_DOT_PRAISE;
        gLastDot = dot;
        if (startPraise) {
            [gPanel.contentView layoutSubtreeIfNeeded];
            playPraise();
        }

        NSArray<NSString *> *lines = is.length ? [is componentsSeparatedByString:@"\n"] : @[];
        NSView *root = gPanel.contentView;
        // 面板正显示着才做逐个胶囊的动画；刚出现时整体淡入就够了。
        BOOL animate = gWantVisible && gPanel.visible && gPanel.alphaValue > 0.01;
        [root layoutSubtreeIfNeeded];
        NSMutableDictionary<NSValue *, NSValue *> *oldFrames = [NSMutableDictionary dictionary];
        for (NSView *v in gStack.arrangedSubviews) {
            if (!v.hidden) oldFrames[[NSValue valueWithNonretainedObject:v]] = [NSValue valueWithRect:v.frame];
        }

        NSMutableArray<NSView *> *appearing = [NSMutableArray array];
        for (int i = 0; i < MAX_ISSUE_PILLS; i++) {
            NSArray<NSString *> *f = i < (int)lines.count ? [lines[i] componentsSeparatedByString:@"\t"] : nil;
            if (f.count == 1 && f[0].length) {
                // 只有一段：普通灰字（划词翻译单词时的释义）
                gIssueLabels[i].attributedStringValue = [[NSAttributedString alloc] initWithString:f[0] attributes:@{
                    NSFontAttributeName: [NSFont systemFontOfSize:12], NSForegroundColorAttributeName: lbDict()}];
                if (gIssuePills[i].hidden) {
                    gIssuePills[i].hidden = NO;
                    [appearing addObject:gIssuePills[i]];
                }
            } else if (f.count >= 2) {
                gIssueLabels[i].attributedStringValue = issueText(f[0], f[1], f.count > 2 ? f[2] : @"");
                if (gIssuePills[i].hidden) {
                    gIssuePills[i].hidden = NO;
                    [appearing addObject:gIssuePills[i]];
                }
            } else {
                gIssuePills[i].hidden = YES;
            }
        }
        if (!animate) {
            for (NSView *v in appearing) v.alphaValue = 1;
            return;
        }

        // 先排到最终位置，再把已有胶囊放回原位、新胶囊放到下方 6pt 透明，然后一起动画过去：
        // 新胶囊上滑淡入，已有的胶囊（比如主胶囊被顶上去）平滑移动。
        [root layoutSubtreeIfNeeded];
        NSMutableArray<NSView *> *views = [NSMutableArray array];
        NSMutableArray<NSValue *> *targets = [NSMutableArray array];
        for (NSView *v in gStack.arrangedSubviews) {
            if (v.hidden) continue;
            NSRect target = v.frame;
            NSValue *old = oldFrames[[NSValue valueWithNonretainedObject:v]];
            if ([appearing containsObject:v]) {
                v.alphaValue = 0;
                [v setFrameOrigin:NSMakePoint(target.origin.x, target.origin.y - 6)];
            } else if (old && !NSEqualPoints(old.rectValue.origin, target.origin)) {
                [v setFrameOrigin:old.rectValue.origin];
            } else {
                continue;
            }
            [views addObject:v];
            [targets addObject:[NSValue valueWithRect:target]];
        }
        [NSAnimationContext runAnimationGroup:^(NSAnimationContext *ctx) {
            ctx.duration = 0.22;
            ctx.timingFunction = [CAMediaTimingFunction functionWithName:kCAMediaTimingFunctionEaseOut];
            for (NSUInteger i = 0; i < views.count; i++) {
                views[i].animator.frameOrigin = targets[i].rectValue.origin;
                views[i].animator.alphaValue = 1;
            }
        }];
    }
}

void bubble_move(int x, int y, int above) {
    onMain(^{
        gStackBottom.active = above != 0;
        gStackTop.active = above == 0;
        // AX 坐标（左上原点）→ AppKit（主屏左下原点）
        CGFloat primaryH = NSScreen.screens.firstObject.frame.size.height;
        [gPanel setFrameOrigin:NSMakePoint(x, primaryH - y - gPanel.frame.size.height)];
    });
}

// 出现淡入、消失淡出；动画中途反向时以最后一次调用为准。
void bubble_show(void) {
    onMain(^{
        if (gWantVisible) return;
        gWantVisible = YES;
        startHoverTimer();
        [gPanel orderFrontRegardless];
        fadeTo(gHover ? 1.0 : gOpacity, 0.16, nil);
    });
}

void bubble_hide(void) {
    onMain(^{
        if (!gWantVisible) return;
        gWantVisible = NO;
        gHover = NO;
        gPanel.ignoresMouseEvents = YES;
        fadeTo(0, 0.14, ^{
            if (!gWantVisible) {
                [gPanel orderOut:nil];
                stopHoverTimer();
            }
        });
    });
}

// 菜单栏语泡图标的屏幕矩形（AX 坐标）：读不到输入框时，提示从图标下方出来。读不到返回 0。
int status_item_rect(double *x, double *y, double *w, double *h) {
    __block int ok = 0;
    dispatch_block_t b = ^{
        NSWindow *win = gStatusItem.button.window;
        if (!win) return;
        NSRect f = win.frame;
        CGFloat primaryH = NSScreen.screens.firstObject.frame.size.height;
        *x = f.origin.x; *y = primaryH - NSMaxY(f); *w = f.size.width; *h = f.size.height;
        ok = 1;
    };
    if ([NSThread isMainThread]) b();
    else dispatch_sync(dispatch_get_main_queue(), b);
    return ok;
}

int screens_work_areas(ScreenRect *out, int max) {
    __block int n = 0;
    dispatch_block_t b = ^{
        NSArray<NSScreen *> *screens = NSScreen.screens;
        CGFloat primaryH = screens.firstObject.frame.size.height;
        for (NSScreen *s in screens) {
            if (n >= max) break;
            NSRect v = s.visibleFrame; // 去掉菜单栏和 Dock
            out[n].x = v.origin.x;
            out[n].y = primaryH - v.origin.y - v.size.height;
            out[n].w = v.size.width;
            out[n].h = v.size.height;
            n++;
        }
    };
    if ([NSThread isMainThread]) b();
    else dispatch_sync(dispatch_get_main_queue(), b);
    return n;
}

void open_accessibility_settings(void) {
    onMain(^{
        [[NSWorkspace sharedWorkspace] openURL:
            [NSURL URLWithString:@"x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility"]];
    });
}
