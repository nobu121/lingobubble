#import "compose_darwin.h"
#import <Cocoa/Cocoa.h>
#import <QuartzCore/QuartzCore.h>
#include "_cgo_export.h"

// ── 面板：不激活本 App，但能成为 key window（像 Spotlight / Alfred）───────────
//
//  ┌──────────────────────────────────────────────┐
//  │ [图标] 写给 微信                       → 英语  │  ← 顶栏 11pt
//  │ 正文（15pt，自动长高；拖下边缘可调高度）          │
//  │                       ↩ 填入 · ⇧↩ 换行 · esc 关闭 │  ← 底栏 11pt
//  │                    ───                        │  ← 拖动条
//  └──────────────────────────────────────────────┘

@interface LBComposePanel : NSPanel
@end
@implementation LBComposePanel
- (BOOL)canBecomeKeyWindow { return YES; }
- (BOOL)canBecomeMainWindow { return NO; }
@end

@interface LBComposeDelegate : NSObject <NSTextViewDelegate>
@end

// 正文：输入法组字（拼音还没上屏）时不会发「内容变了」，要在这里另外刷新提示文字。
@interface LBComposeTextView : NSTextView
@end

// 底边拖动条：上下拖调整正文最小高度，记在 NSUserDefaults 里，下次打开沿用。
@interface LBResizeGrip : NSView
@end

// 顶栏拖动区：拖它移动输入框；位置按目标 App 记住，下次在同一个 App 里打开出现在原处。
@interface LBDragArea : NSView
@end

static NSString *gComposeBundle; // 当前目标 App 的 BundleID（记位置用）
static NSString *posKey(void) { return [@"LBComposePos." stringByAppendingString:gComposeBundle ?: @"?"]; }

static LBComposePanel *gCompose;
static NSView *gComposeBG, *gComposeShadow, *gGripBar;
static BOOL gComposeClosing; // 正在淡出：已经算关了
static volatile int gComposeOpenFlag; // 开着（且不在淡出）：主循环每 200ms 读一次，不用切主线程
static NSTextView *gComposeText;
static NSTextField *gComposeHint, *gComposeTitle, *gComposeTarget, *gComposeKeys;
static NSImageView *gComposeIcon;
static LBComposeDelegate *gComposeDelegate;
static NSLayoutConstraint *gComposeTextH;

#define COMPOSE_W 540
#define COMPOSE_M 22   // 窗口四周的透明边距：留给自己画的阴影（系统阴影按矩形算，圆角处会出黑边）
#define COMPOSE_PAD 14
#define COMPOSE_BAR_H 16
#define COMPOSE_GAP 8
#define COMPOSE_TEXT_MIN 24
#define COMPOSE_TEXT_MAX 360
static NSString *const kUserTextH = @"LBComposeTextHeight";

static CGFloat primaryHeight(void) { return NSScreen.screens.firstObject.frame.size.height; }

static BOOL composeDark(void) {
    NSAppearanceName n = [NSApp.effectiveAppearance bestMatchFromAppearancesWithNames:@[NSAppearanceNameAqua, NSAppearanceNameDarkAqua]];
    return [n isEqualToString:NSAppearanceNameDarkAqua];
}

static CGFloat userTextHeight(void) {
    CGFloat h = [[NSUserDefaults standardUserDefaults] doubleForKey:kUserTextH];
    return h > 0 ? h : COMPOSE_TEXT_MIN;
}

// 正文高度 = max(内容高度, 用户拖出来的高度)，再夹在上下限之间；面板顶边不动，往下长。
static void relayout(void) {
    NSLayoutManager *lm = gComposeText.layoutManager;
    [lm ensureLayoutForTextContainer:gComposeText.textContainer];
    CGFloat content = [lm usedRectForTextContainer:gComposeText.textContainer].size.height + gComposeText.textContainerInset.height * 2;
    CGFloat textH = MIN(MAX(MAX(content, userTextHeight()), COMPOSE_TEXT_MIN), COMPOSE_TEXT_MAX);
    gComposeTextH.constant = textH;
    CGFloat total = COMPOSE_PAD + COMPOSE_BAR_H + COMPOSE_GAP + textH + COMPOSE_GAP + COMPOSE_BAR_H + COMPOSE_PAD + 2 * COMPOSE_M;
    NSRect f = gCompose.frame;
    if (fabs(f.size.height - total) > 0.5) {
        [gCompose setFrame:NSMakeRect(f.origin.x, NSMaxY(f) - total, f.size.width, total) display:YES];
    }
}

// 提示文字：有内容或正在组字（拼音未上屏）时都隐藏。
static void updateHint(void) {
    gComposeHint.hidden = gComposeText.string.length > 0 || gComposeText.hasMarkedText;
}

static void composeChanged(void) {
    updateHint();
    relayout();
    goComposeChanged();
}

@implementation LBResizeGrip {
    CGFloat _startY, _startH;
}
- (void)resetCursorRects { [self addCursorRect:self.bounds cursor:[NSCursor resizeUpDownCursor]]; }
- (BOOL)acceptsFirstMouse:(NSEvent *)e { return YES; }
- (void)mouseDown:(NSEvent *)e {
    _startY = [NSEvent mouseLocation].y;
    _startH = gComposeTextH.constant;
}
- (void)mouseDragged:(NSEvent *)e {
    CGFloat dy = _startY - [NSEvent mouseLocation].y; // 往下拖变高
    CGFloat h = MIN(MAX(_startH + dy, COMPOSE_TEXT_MIN), COMPOSE_TEXT_MAX);
    [[NSUserDefaults standardUserDefaults] setDouble:h forKey:kUserTextH];
    relayout();
}
- (void)mouseUp:(NSEvent *)e {
    // 拖得比内容还矮：记成内容高度，避免下次打开空框时太高或太矮的突兀
    [gCompose makeFirstResponder:gComposeText];
}
@end

@implementation LBDragArea
- (void)resetCursorRects { [self addCursorRect:self.bounds cursor:[NSCursor openHandCursor]]; }
- (BOOL)acceptsFirstMouse:(NSEvent *)e { return YES; }
- (BOOL)mouseDownCanMoveWindow { return YES; }
- (void)mouseDown:(NSEvent *)e {
    [[NSCursor closedHandCursor] push];
    [self.window performWindowDragWithEvent:e];
}
- (void)mouseUp:(NSEvent *)e { [NSCursor pop]; }
@end

@implementation LBComposeTextView
// ⌘A / ⌘C / ⌘X / ⌘V / ⌘Z / ⇧⌘Z：这些平时靠 App 的「编辑」菜单分发，语泡是菜单栏小工具、没有编辑菜单，
// 输入框又是不激活本 App 的面板，按键没人接——在这里直接处理。
- (BOOL)performKeyEquivalent:(NSEvent *)e {
    NSEventModifierFlags m = e.modifierFlags & NSEventModifierFlagDeviceIndependentFlagsMask;
    NSString *k = e.charactersIgnoringModifiers.lowercaseString;
    if (m == NSEventModifierFlagCommand) {
        if ([k isEqualToString:@"a"]) { [self selectAll:nil]; return YES; }
        if ([k isEqualToString:@"c"]) { [self copy:nil]; return YES; }
        if ([k isEqualToString:@"x"]) { [self cut:nil]; return YES; }
        if ([k isEqualToString:@"v"]) { [self pasteAsPlainText:nil]; return YES; }
        if ([k isEqualToString:@"z"]) { [self.undoManager undo]; return YES; }
    }
    if (m == (NSEventModifierFlagCommand | NSEventModifierFlagShift) && [k isEqualToString:@"z"]) {
        [self.undoManager redo];
        return YES;
    }
    return [super performKeyEquivalent:e];
}

- (void)setMarkedText:(id)string selectedRange:(NSRange)sel replacementRange:(NSRange)rep {
    [super setMarkedText:string selectedRange:sel replacementRange:rep];
    updateHint();
}
- (void)unmarkText {
    [super unmarkText];
    updateHint();
}
@end

@implementation LBComposeDelegate
- (void)textDidChange:(NSNotification *)n { composeChanged(); }
- (void)textViewDidChangeSelection:(NSNotification *)n { goComposeChanged(); }
- (BOOL)textView:(NSTextView *)tv doCommandBySelector:(SEL)sel {
    if (tv.hasMarkedText) return NO; // 输入法组字中：回车是上屏，交给输入法
    if (sel == @selector(insertNewline:)) {
        if (NSApp.currentEvent.modifierFlags & NSEventModifierFlagShift) {
            [tv insertNewlineIgnoringFieldEditor:nil]; // ⇧Enter 换行
        } else {
            goComposeSubmit(); // Enter 填入
        }
        return YES;
    }
    if (sel == @selector(cancelOperation:)) { // Esc：关掉，草稿留着
        goComposeCancel();
        return YES;
    }
    return NO;
}
@end

static NSTextField *smallLabel(void) {
    NSTextField *f = [NSTextField labelWithString:@""];
    f.font = [NSFont systemFontOfSize:11];
    f.textColor = [NSColor secondaryLabelColor];
    f.translatesAutoresizingMaskIntoConstraints = NO;
    f.lineBreakMode = NSLineBreakByTruncatingTail;
    return f;
}

static void buildCompose(void) {
    if (gCompose) return;
    gCompose = [[LBComposePanel alloc] initWithContentRect:NSMakeRect(0, 0, COMPOSE_W + 2 * COMPOSE_M, 100)
                                                 styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
                                                   backing:NSBackingStoreBuffered defer:NO];
    gCompose.floatingPanel = YES;
    gCompose.becomesKeyOnlyIfNeeded = NO;
    gCompose.hidesOnDeactivate = NO;
    gCompose.level = NSStatusWindowLevel;
    gCompose.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorFullScreenAuxiliary;
    gCompose.opaque = NO;
    gCompose.backgroundColor = [NSColor clearColor];
    gCompose.hasShadow = NO; // 系统阴影按矩形算，圆角外会出黑边；阴影自己画（gComposeShadow）

    // 窗口 = 透明根视图；里面一层带圆角阴影的垫底 + 一张圆角卡片，四周留 COMPOSE_M 的边距给阴影
    NSView *root = [[NSView alloc] init];
    root.wantsLayer = YES;
    gCompose.contentView = root;
    gComposeShadow = [[NSView alloc] init];
    gComposeShadow.wantsLayer = YES;
    gComposeShadow.translatesAutoresizingMaskIntoConstraints = NO;
    gComposeShadow.layer.cornerRadius = 16;
    gComposeShadow.layer.shadowColor = [NSColor blackColor].CGColor;
    gComposeShadow.layer.shadowOpacity = 0.28;
    gComposeShadow.layer.shadowRadius = 18;
    gComposeShadow.layer.shadowOffset = CGSizeMake(0, -6);
    gComposeBG = [[NSView alloc] init];
    gComposeBG.wantsLayer = YES;
    gComposeBG.translatesAutoresizingMaskIntoConstraints = NO;
    gComposeBG.layer.cornerRadius = 16;
    gComposeBG.layer.borderWidth = 1;
    gComposeBG.layer.masksToBounds = YES;
    [root addSubview:gComposeShadow];
    [root addSubview:gComposeBG];
    for (NSView *v in @[gComposeShadow, gComposeBG]) {
        [NSLayoutConstraint activateConstraints:@[
            [v.leadingAnchor constraintEqualToAnchor:root.leadingAnchor constant:COMPOSE_M],
            [v.trailingAnchor constraintEqualToAnchor:root.trailingAnchor constant:-COMPOSE_M],
            [v.topAnchor constraintEqualToAnchor:root.topAnchor constant:COMPOSE_M],
            [v.bottomAnchor constraintEqualToAnchor:root.bottomAnchor constant:-COMPOSE_M],
        ]];
    }

    // 顶栏：目标 App 图标 + 「写给 X」，右边目标语
    gComposeIcon = [[NSImageView alloc] init];
    gComposeIcon.translatesAutoresizingMaskIntoConstraints = NO;
    gComposeIcon.imageScaling = NSImageScaleProportionallyUpOrDown;
    gComposeTitle = smallLabel();
    gComposeTarget = smallLabel();
    gComposeTarget.alignment = NSTextAlignmentRight;

    // 正文
    NSScrollView *sv = [[NSScrollView alloc] init];
    sv.translatesAutoresizingMaskIntoConstraints = NO;
    sv.drawsBackground = NO;
    sv.hasVerticalScroller = YES;
    sv.autohidesScrollers = YES;
    sv.scrollerStyle = NSScrollerStyleOverlay;
    gComposeText = [[LBComposeTextView alloc] init];
    gComposeText.richText = NO;
    gComposeText.drawsBackground = NO;
    gComposeText.font = [NSFont systemFontOfSize:15];
    NSMutableParagraphStyle *ps = [[NSMutableParagraphStyle alloc] init];
    ps.lineSpacing = 3;
    gComposeText.defaultParagraphStyle = ps;
    gComposeText.typingAttributes = @{NSFontAttributeName: [NSFont systemFontOfSize:15], NSParagraphStyleAttributeName: ps,
                                      NSForegroundColorAttributeName: [NSColor labelColor]};
    gComposeText.textContainerInset = NSMakeSize(0, 2);
    gComposeText.textContainer.lineFragmentPadding = 0;
    gComposeText.verticallyResizable = YES;
    gComposeText.horizontallyResizable = NO;
    gComposeText.autoresizingMask = NSViewWidthSizable;
    gComposeText.textContainer.widthTracksTextView = YES;
    gComposeText.allowsUndo = YES;
    gComposeText.automaticQuoteSubstitutionEnabled = NO;
    gComposeText.automaticDashSubstitutionEnabled = NO;
    gComposeText.automaticSpellingCorrectionEnabled = NO; // 纠错交给语泡
    gComposeText.continuousSpellCheckingEnabled = NO;
    gComposeDelegate = [[LBComposeDelegate alloc] init];
    gComposeText.delegate = gComposeDelegate;
    sv.documentView = gComposeText;

    gComposeHint = [NSTextField labelWithString:@"用中文或英文写，停一下语泡会帮你检查"];
    gComposeHint.font = [NSFont systemFontOfSize:15];
    gComposeHint.textColor = [NSColor placeholderTextColor];
    gComposeHint.translatesAutoresizingMaskIntoConstraints = NO;

    // 底栏：操作提示；最下面一条拖动条
    gComposeKeys = smallLabel();
    gComposeKeys.stringValue = @"↩ 填入   ⇧↩ 换行   esc 关闭（草稿会留着）";
    gComposeKeys.textColor = [NSColor tertiaryLabelColor];
    gComposeKeys.alignment = NSTextAlignmentRight;
    LBResizeGrip *grip = [[LBResizeGrip alloc] init];
    grip.translatesAutoresizingMaskIntoConstraints = NO;
    gGripBar = [[NSView alloc] init];
    gGripBar.wantsLayer = YES;
    gGripBar.layer.cornerRadius = 2;
    gGripBar.translatesAutoresizingMaskIntoConstraints = NO;
    [grip addSubview:gGripBar];

    LBDragArea *drag = [[LBDragArea alloc] init];
    drag.translatesAutoresizingMaskIntoConstraints = NO;
    for (NSView *v in @[gComposeIcon, gComposeTitle, gComposeTarget, sv, gComposeHint, gComposeKeys, grip, drag]) [gComposeBG addSubview:v];
    // 拖完记位置（左上角，AppKit 坐标）
    [[NSNotificationCenter defaultCenter] addObserverForName:NSWindowDidMoveNotification object:gCompose queue:nil usingBlock:^(NSNotification *n) {
        // 只记用户拖的：程序自己摆位置（打开、长高）时鼠标没按着
        if (!gCompose.visible || !([NSEvent pressedMouseButtons] & 1)) return;
        NSRect f = NSInsetRect(gCompose.frame, COMPOSE_M, COMPOSE_M); // 记卡片的左上角
        [[NSUserDefaults standardUserDefaults] setObject:@[@(NSMinX(f)), @(NSMaxY(f))] forKey:posKey()];
    }];
    gComposeTextH = [sv.heightAnchor constraintEqualToConstant:COMPOSE_TEXT_MIN];
    CGFloat pad = 18; // 左右留白比上下大一点，读起来松一些
    [NSLayoutConstraint activateConstraints:@[
        [gComposeIcon.leadingAnchor constraintEqualToAnchor:gComposeBG.leadingAnchor constant:pad],
        [gComposeIcon.topAnchor constraintEqualToAnchor:gComposeBG.topAnchor constant:COMPOSE_PAD],
        [gComposeIcon.widthAnchor constraintEqualToConstant:COMPOSE_BAR_H],
        [gComposeIcon.heightAnchor constraintEqualToConstant:COMPOSE_BAR_H],
        [gComposeTitle.leadingAnchor constraintEqualToAnchor:gComposeIcon.trailingAnchor constant:6],
        [gComposeTitle.centerYAnchor constraintEqualToAnchor:gComposeIcon.centerYAnchor],
        [gComposeTarget.trailingAnchor constraintEqualToAnchor:gComposeBG.trailingAnchor constant:-pad],
        [gComposeTarget.centerYAnchor constraintEqualToAnchor:gComposeIcon.centerYAnchor],
        [gComposeTarget.leadingAnchor constraintGreaterThanOrEqualToAnchor:gComposeTitle.trailingAnchor constant:8],

        [sv.leadingAnchor constraintEqualToAnchor:gComposeBG.leadingAnchor constant:pad],
        [sv.trailingAnchor constraintEqualToAnchor:gComposeBG.trailingAnchor constant:-pad],
        [sv.topAnchor constraintEqualToAnchor:gComposeIcon.bottomAnchor constant:COMPOSE_GAP],
        gComposeTextH,
        [gComposeHint.leadingAnchor constraintEqualToAnchor:sv.leadingAnchor],
        [gComposeHint.topAnchor constraintEqualToAnchor:sv.topAnchor constant:2],

        [gComposeKeys.trailingAnchor constraintEqualToAnchor:gComposeBG.trailingAnchor constant:-pad],
        [gComposeKeys.topAnchor constraintEqualToAnchor:sv.bottomAnchor constant:COMPOSE_GAP],
        [gComposeKeys.heightAnchor constraintEqualToConstant:COMPOSE_BAR_H],

        // 顶栏整条都能拖（盖在图标和文字上面，它们本来也不用点）
        [drag.leadingAnchor constraintEqualToAnchor:gComposeBG.leadingAnchor],
        [drag.trailingAnchor constraintEqualToAnchor:gComposeBG.trailingAnchor],
        [drag.topAnchor constraintEqualToAnchor:gComposeBG.topAnchor],
        [drag.bottomAnchor constraintEqualToAnchor:sv.topAnchor constant:-2],

        [grip.leadingAnchor constraintEqualToAnchor:gComposeBG.leadingAnchor],
        [grip.trailingAnchor constraintEqualToAnchor:gComposeBG.trailingAnchor],
        [grip.bottomAnchor constraintEqualToAnchor:gComposeBG.bottomAnchor],
        [grip.heightAnchor constraintEqualToConstant:10],
        [gGripBar.centerXAnchor constraintEqualToAnchor:grip.centerXAnchor],
        [gGripBar.centerYAnchor constraintEqualToAnchor:grip.centerYAnchor],
        [gGripBar.widthAnchor constraintEqualToConstant:36],
        [gGripBar.heightAnchor constraintEqualToConstant:4],
    ]];
}

// 颜色和语泡气泡一套：浅色白底 / 深色深灰，细描边；跟随系统深浅色。
static void applyComposeColors(void) {
    BOOL dark = composeDark();
    gComposeBG.layer.backgroundColor = (dark ? [NSColor colorWithSRGBRed:0.173 green:0.173 blue:0.18 alpha:1]
                                             : [NSColor whiteColor]).CGColor; // 不透明：后面的窗口不会透出来
    gComposeShadow.layer.backgroundColor = gComposeBG.layer.backgroundColor; // 阴影按这块的形状投
    gComposeShadow.layer.shadowOpacity = dark ? 0.55 : 0.28;
    gComposeBG.layer.borderColor = (dark ? [NSColor colorWithWhite:1 alpha:0.18] : [NSColor colorWithWhite:0 alpha:0.14]).CGColor;
    gGripBar.layer.backgroundColor = (dark ? [NSColor colorWithWhite:1 alpha:0.18] : [NSColor colorWithWhite:0 alpha:0.14]).CGColor;
    gComposeText.textColor = [NSColor labelColor];
    gComposeText.insertionPointColor = [NSColor controlAccentColor];
}

static void onMainAsync(dispatch_block_t b) {
    if ([NSThread isMainThread]) b();
    else dispatch_async(dispatch_get_main_queue(), b);
}

static void onMainSync(dispatch_block_t b) {
    if ([NSThread isMainThread]) b();
    else dispatch_sync(dispatch_get_main_queue(), b);
}

// 顶栏标题；warn 时用橙色（没选中输入框，填回会落空）。
void compose_set_title(const char *title, int warn) {
    NSString *t = title ? ([NSString stringWithUTF8String:title] ?: @"") : @"";
    onMainAsync(^{
        if (!gComposeTitle) return;
        gComposeTitle.stringValue = t;
        gComposeTitle.textColor = warn ? [NSColor systemOrangeColor] : [NSColor secondaryLabelColor];
    });
}

void compose_open(double anchorX, double anchorY, const char *text, const char *appName, int pid, const char *targetLabel) {
    NSString *t = text ? ([NSString stringWithUTF8String:text] ?: @"") : @"";
    NSString *app = appName ? ([NSString stringWithUTF8String:appName] ?: @"") : @"";
    NSString *target = targetLabel ? ([NSString stringWithUTF8String:targetLabel] ?: @"") : @"";
    onMainAsync(^{
        buildCompose();
        applyComposeColors();
        NSRunningApplication *ra = [NSRunningApplication runningApplicationWithProcessIdentifier:pid];
        gComposeIcon.image = ra.icon;
        gComposeBundle = ra.bundleIdentifier;
        gComposeTitle.stringValue = app.length ? app : @"语泡输入框"; // Go 传进来的是整句标题
        gComposeTitle.textColor = [NSColor secondaryLabelColor];
        gComposeTarget.stringValue = target.length ? [NSString stringWithFormat:@"→ %@", target] : @"";
        gComposeText.string = t;
        updateHint();
        // 顶边贴在锚点上方一点；左右、上下都裁进屏幕
        NSScreen *scr = NSScreen.mainScreen;
        NSPoint p = NSMakePoint(anchorX, primaryHeight() - anchorY);
        for (NSScreen *s in NSScreen.screens) if (NSPointInRect(p, s.frame)) { scr = s; break; }
        NSRect vf = scr.visibleFrame;
        CGFloat x = MIN(MAX(anchorX - 24, NSMinX(vf) + 8), NSMaxX(vf) - COMPOSE_W - 8);
        CGFloat top = MIN(p.y + 24, NSMaxY(vf) - 8);
        // 这个 App 里拖过：用记住的位置（还在某块屏幕上才用）
        NSArray *saved = [[NSUserDefaults standardUserDefaults] arrayForKey:posKey()];
        if (saved.count == 2) {
            CGFloat sx = [saved[0] doubleValue], sy = [saved[1] doubleValue];
            for (NSScreen *s in NSScreen.screens) {
                if (NSPointInRect(NSMakePoint(sx + 20, sy - 20), s.visibleFrame)) { x = sx; top = sy; break; }
            }
        }
        // x / top 是卡片的左上角；窗口要再往外扩 COMPOSE_M 留给阴影
        [gCompose setFrame:NSMakeRect(x - COMPOSE_M, top + COMPOSE_M - 100, COMPOSE_W + 2 * COMPOSE_M, 100) display:NO];
        relayout();
        NSRect f = gCompose.frame;
        if (NSMinY(f) + COMPOSE_M < NSMinY(vf) + 8) { // 太靠下放不下：整体往上挪
            f.origin.y = NSMinY(vf) + 8 - COMPOSE_M;
            [gCompose setFrame:f display:NO];
        }
        // 出现动画：淡入，同时从下方 6pt 升上来（和气泡一个节奏）
        gComposeClosing = NO;
        gComposeOpenFlag = 1;
        NSRect final = gCompose.frame;
        gCompose.alphaValue = 0;
        [gCompose setFrameOrigin:NSMakePoint(final.origin.x, final.origin.y - 6)];
        [gCompose makeKeyAndOrderFront:nil];
        [gCompose makeFirstResponder:gComposeText];
        gComposeText.selectedRange = NSMakeRange(t.length, 0);
        composeChanged();
        [NSAnimationContext runAnimationGroup:^(NSAnimationContext *ctx) {
            ctx.duration = 0.18;
            ctx.timingFunction = [CAMediaTimingFunction functionWithName:kCAMediaTimingFunctionEaseOut];
            gCompose.animator.alphaValue = 1;
            [gCompose.animator setFrameOrigin:final.origin];
        }];
    });
}

// 关闭动画：淡出并往下沉 4pt，结束后再收起、清空。淡出期间就算已经关了（compose_is_open 返回 0）。
void compose_close(void) {
    onMainAsync(^{
        if (!gCompose.visible || gComposeClosing) return;
        gComposeClosing = YES;
        gComposeOpenFlag = 0;
        NSPoint o = gCompose.frame.origin;
        [NSAnimationContext runAnimationGroup:^(NSAnimationContext *ctx) {
            ctx.duration = 0.14;
            ctx.timingFunction = [CAMediaTimingFunction functionWithName:kCAMediaTimingFunctionEaseIn];
            gCompose.animator.alphaValue = 0;
            [gCompose.animator setFrameOrigin:NSMakePoint(o.x, o.y - 4)];
        } completionHandler:^{
            if (!gComposeClosing) return; // 淡出途中又被打开了
            [gCompose orderOut:nil];
            gCompose.alphaValue = 1;
            gComposeText.string = @"";
            gComposeClosing = NO;
        }];
    });
}

int compose_is_open(void) {
    return gComposeOpenFlag;
}

int compose_replace(int loc, int len, const char *expectC, const char *textC) {
    NSString *expect = [NSString stringWithUTF8String:expectC] ?: @"";
    NSString *text = [NSString stringWithUTF8String:textC] ?: @"";
    __block int ok = 0;
    onMainSync(^{
        NSString *all = gComposeText.string;
        NSRange r = NSMakeRange((NSUInteger)loc, (NSUInteger)len);
        if (NSMaxRange(r) > all.length || ![[all substringWithRange:r] isEqualToString:expect]) return;
        // 走 NSTextView 的编辑接口：进撤销栈（⌘Z 能撤）
        if ([gComposeText shouldChangeTextInRange:r replacementString:text]) {
            [gComposeText.textStorage replaceCharactersInRange:r withString:text];
            [gComposeText didChangeText];
            gComposeText.selectedRange = NSMakeRange(r.location + text.length, 0);
            ok = 1;
        }
    });
    return ok;
}

char *compose_snapshot(int *caret, double *bx, double *by, double *bw, double *bh,
                       double *cx, double *cy, double *cw, double *ch) {
    __block char *out = NULL;
    onMainSync(^{
        if (!gCompose.visible) return;
        NSString *s = gComposeText.string ?: @"";
        out = strdup(s.UTF8String);
        NSRange sel = gComposeText.selectedRange;
        *caret = (int)sel.location;
        NSRect f = NSInsetRect(gCompose.frame, COMPOSE_M, COMPOSE_M); // 卡片本身，不含阴影边距
        *bx = f.origin.x; *by = primaryHeight() - NSMaxY(f); *bw = f.size.width; *bh = f.size.height;
        NSRect cr = [gComposeText firstRectForCharacterRange:NSMakeRange(sel.location, 0) actualRange:NULL]; // 屏幕坐标
        if (cr.size.height <= 0) cr.size.height = 17;
        *cx = cr.origin.x; *cy = primaryHeight() - NSMaxY(cr); *cw = MAX(cr.size.width, 1); *ch = cr.size.height;
    });
    return out;
}

// 粘贴到前台 App（不先全选）：备份剪贴板 → 设文字 → ⌘V → 0.5s 后恢复。
void paste_only(const char *textC) {
    NSString *text = [NSString stringWithUTF8String:textC] ?: @"";
    __block NSMutableArray<NSPasteboardItem *> *saved = [NSMutableArray array];
    __block NSInteger mine = 0;
    onMainSync(^{
        NSPasteboard *pb = NSPasteboard.generalPasteboard;
        for (NSPasteboardItem *it in pb.pasteboardItems) {
            NSPasteboardItem *copy = [[NSPasteboardItem alloc] init];
            for (NSPasteboardType t in it.types) {
                NSData *d = [it dataForType:t];
                if (d) [copy setData:d forType:t];
            }
            [saved addObject:copy];
        }
        [pb clearContents];
        [pb setString:text forType:NSPasteboardTypeString];
        mine = pb.changeCount;
    });
    CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateCombinedSessionState);
    CGEventRef down = CGEventCreateKeyboardEvent(src, (CGKeyCode)9 /* V */, true);
    CGEventRef up = CGEventCreateKeyboardEvent(src, (CGKeyCode)9, false);
    CGEventSetFlags(down, kCGEventFlagMaskCommand);
    CGEventSetFlags(up, kCGEventFlagMaskCommand);
    CGEventPost(kCGHIDEventTap, down);
    CGEventPost(kCGHIDEventTap, up);
    CFRelease(down);
    CFRelease(up);
    if (src) CFRelease(src);
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(0.5 * NSEC_PER_SEC)), dispatch_get_main_queue(), ^{
        NSPasteboard *pb = NSPasteboard.generalPasteboard;
        if (pb.changeCount != mine) return;
        [pb clearContents];
        if (saved.count) [pb writeObjects:saved];
    });
}
