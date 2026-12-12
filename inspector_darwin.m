//go:build darwin && dev

// 开发版调试工具：元素检查器（⌃⌥I）。
//
// 第一次按：进入检查模式。鼠标下的元素用红框标出，旁边小面板实时显示它的属性和从窗口到它的路径。
// 第二次按：把当前元素的详情、往下几层的子树、语泡视角下的焦点输入框，追加写进
//          ~/Library/Logs/LingoBubble-inspect.txt 并复制到剪贴板，然后退出检查模式。
#import "inspector_darwin.h"
#import "ax_darwin.h"
#import <Cocoa/Cocoa.h>
#import <ApplicationServices/ApplicationServices.h>

static NSPanel *gHiPanel;   // 红框
static NSPanel *gInfoPanel; // 属性面板
static NSTextView *gInfoText;
static NSTimer *gTimer;
static AXUIElementRef gCurrent;
static BOOL gActive;

// ── AX 小工具（ax_darwin.m 里的是文件内私有的，这里各自一份） ─────────────

static CFTypeRef attrOf(AXUIElementRef el, CFStringRef name) {
    CFTypeRef v = NULL;
    if (AXUIElementCopyAttributeValue(el, name, &v) == kAXErrorSuccess) return v;
    return NULL;
}

static NSString *strOf(AXUIElementRef el, CFStringRef name) {
    CFTypeRef v = attrOf(el, name);
    NSString *s = nil;
    if (v && CFGetTypeID(v) == CFStringGetTypeID()) s = [(__bridge NSString *)v copy];
    else if (v && CFGetTypeID(v) == CFAttributedStringGetTypeID()) s = [[(__bridge NSAttributedString *)v string] copy];
    if (v) CFRelease(v);
    return s;
}

static BOOL rectOf(AXUIElementRef el, CGRect *out) {
    CFTypeRef pv = attrOf(el, kAXPositionAttribute), sv = attrOf(el, kAXSizeAttribute);
    BOOL ok = NO;
    CGPoint p; CGSize s;
    if (pv && sv && AXValueGetValue((AXValueRef)pv, kAXValueTypeCGPoint, &p) && AXValueGetValue((AXValueRef)sv, kAXValueTypeCGSize, &s)) {
        *out = CGRectMake(p.x, p.y, s.width, s.height);
        ok = YES;
    }
    if (pv) CFRelease(pv);
    if (sv) CFRelease(sv);
    return ok;
}

static NSString *shortText(NSString *s, NSUInteger n) {
    if (!s) return @"";
    NSString *t = [[s stringByReplacingOccurrencesOfString:@"\n" withString:@"⏎"] stringByReplacingOccurrencesOfString:@"​" withString:@"·"];
    return t.length > n ? [[t substringToIndex:n] stringByAppendingString:@"…"] : t;
}

// 一行简述：AXTextArea/子角色 #标识 「标题」
static NSString *brief(AXUIElementRef el) {
    NSString *role = strOf(el, kAXRoleAttribute) ?: @"?";
    NSString *sub = strOf(el, kAXSubroleAttribute);
    NSString *ident = strOf(el, CFSTR("AXIdentifier"));
    NSString *title = strOf(el, kAXTitleAttribute);
    NSMutableString *s = [NSMutableString stringWithString:role];
    if (sub.length) [s appendFormat:@"/%@", sub];
    if (ident.length) [s appendFormat:@" #%@", ident];
    if (title.length) [s appendFormat:@" 「%@」", shortText(title, 24)];
    return s;
}

// 从窗口到元素的路径
static NSString *pathOf(AXUIElementRef el) {
    NSMutableArray *parts = [NSMutableArray array];
    AXUIElementRef cur = (AXUIElementRef)CFRetain(el);
    for (int i = 0; i < 30 && cur; i++) {
        NSString *role = strOf(cur, kAXRoleAttribute);
        [parts insertObject:brief(cur) atIndex:0];
        if ([role isEqualToString:@"AXWindow"] || [role isEqualToString:@"AXApplication"]) break;
        CFTypeRef p = attrOf(cur, kAXParentAttribute);
        CFRelease(cur);
        cur = (p && CFGetTypeID(p) == AXUIElementGetTypeID()) ? (AXUIElementRef)p : NULL;
        if (!cur && p) CFRelease(p);
    }
    if (cur) CFRelease(cur);
    return [parts componentsJoinedByString:@"\n  › "];
}

static NSString *describe(AXUIElementRef el) {
    NSMutableString *s = [NSMutableString string];
    pid_t pid = 0;
    AXUIElementGetPid(el, &pid);
    NSRunningApplication *app = [NSRunningApplication runningApplicationWithProcessIdentifier:pid];
    [s appendFormat:@"App      %@（%@，pid %d）\n", app.localizedName ?: @"?", app.bundleIdentifier ?: @"?", pid];
    [s appendFormat:@"元素     %@\n", brief(el)];
    NSString *desc = strOf(el, kAXDescriptionAttribute);
    if (desc.length) [s appendFormat:@"描述     %@\n", shortText(desc, 60)];
    NSString *val = strOf(el, kAXValueAttribute);
    if (val) [s appendFormat:@"值       %@（%lu 字）\n", shortText(val, 80), (unsigned long)val.length];
    NSString *ph = strOf(el, CFSTR("AXPlaceholderValue"));
    if (ph.length) [s appendFormat:@"占位     %@\n", shortText(ph, 60)];
    CGRect r;
    if (rectOf(el, &r)) [s appendFormat:@"位置     %.0f,%.0f  %.0f×%.0f\n", r.origin.x, r.origin.y, r.size.width, r.size.height];
    CFTypeRef sel = attrOf(el, kAXSelectedTextRangeAttribute);
    CFRange range;
    if (sel && CFGetTypeID(sel) == AXValueGetTypeID() && AXValueGetValue((AXValueRef)sel, kAXValueTypeCFRange, &range)) {
        [s appendFormat:@"选区     %ld+%ld\n", (long)range.location, (long)range.length];
    }
    if (sel) CFRelease(sel);
    Boolean settable = false;
    AXUIElementIsAttributeSettable(el, kAXValueAttribute, &settable);
    CFTypeRef f = attrOf(el, kAXFocusedAttribute);
    BOOL focused = f && CFGetTypeID(f) == CFBooleanGetTypeID() && CFBooleanGetValue((CFBooleanRef)f);
    if (f) CFRelease(f);
    CFTypeRef kids = attrOf(el, kAXChildrenAttribute);
    long n = (kids && CFGetTypeID(kids) == CFArrayGetTypeID()) ? (long)CFArrayGetCount((CFArrayRef)kids) : 0;
    if (kids) CFRelease(kids);
    [s appendFormat:@"状态     %@%@子元素 %ld 个\n", focused ? @"聚焦 · " : @"", settable ? @"值可写 · " : @"", n];
    [s appendFormat:@"路径     %@\n", pathOf(el)];
    return s;
}

static void subtree(AXUIElementRef el, int depth, int maxDepth, NSMutableString *out, int *budget) {
    if (depth > maxDepth || *budget <= 0) return;
    (*budget)--;
    NSString *val = strOf(el, kAXValueAttribute);
    [out appendFormat:@"%@%@%@\n", [@"" stringByPaddingToLength:depth * 2 withString:@" " startingAtIndex:0], brief(el),
        val.length ? [NSString stringWithFormat:@" = %@", shortText(val, 50)] : @""];
    CFTypeRef kids = attrOf(el, kAXChildrenAttribute);
    if (kids && CFGetTypeID(kids) == CFArrayGetTypeID()) {
        for (id k in (__bridge NSArray *)kids) subtree((__bridge AXUIElementRef)k, depth + 1, maxDepth, out, budget);
    }
    if (kids) CFRelease(kids);
}

// ── 面板 ─────────────────────────────────────────────────

static NSPanel *makePanel(NSRect frame) {
    NSPanel *p = [[NSPanel alloc] initWithContentRect:frame
                                            styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
                                              backing:NSBackingStoreBuffered defer:NO];
    p.level = NSScreenSaverWindowLevel;
    p.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorFullScreenAuxiliary;
    p.opaque = NO;
    p.backgroundColor = [NSColor clearColor];
    p.ignoresMouseEvents = YES;
    p.hasShadow = NO;
    return p;
}

static void buildPanels(void) {
    if (gHiPanel) return;
    gHiPanel = makePanel(NSMakeRect(0, 0, 10, 10));
    NSView *box = [[NSView alloc] init];
    box.wantsLayer = YES;
    box.layer.borderColor = [NSColor systemRedColor].CGColor;
    box.layer.borderWidth = 2;
    box.layer.backgroundColor = [[NSColor systemRedColor] colorWithAlphaComponent:0.08].CGColor;
    gHiPanel.contentView = box;

    gInfoPanel = makePanel(NSMakeRect(0, 0, 460, 260));
    gInfoPanel.hasShadow = YES;
    NSView *bg = [[NSView alloc] initWithFrame:NSMakeRect(0, 0, 460, 260)];
    bg.wantsLayer = YES;
    bg.layer.backgroundColor = [[NSColor windowBackgroundColor] colorWithAlphaComponent:0.96].CGColor;
    bg.layer.cornerRadius = 10;
    bg.layer.borderWidth = 0.5;
    bg.layer.borderColor = [NSColor separatorColor].CGColor;
    gInfoText = [[NSTextView alloc] initWithFrame:NSInsetRect(bg.bounds, 10, 8)];
    gInfoText.editable = NO;
    gInfoText.drawsBackground = NO;
    gInfoText.font = [NSFont monospacedSystemFontOfSize:11 weight:NSFontWeightRegular];
    gInfoText.textColor = [NSColor labelColor];
    [bg addSubview:gInfoText];
    gInfoPanel.contentView = bg;
}

static CGFloat primaryH(void) { return NSScreen.screens.firstObject.frame.size.height; }

static void showInfo(NSString *text, NSPoint mouseAX) {
    gInfoText.string = text;
    // 面板放在鼠标右下方，放不下就挪到左边 / 上边
    NSScreen *scr = NSScreen.mainScreen;
    for (NSScreen *s in NSScreen.screens) {
        if (NSPointInRect(NSMakePoint(mouseAX.x, primaryH() - mouseAX.y), s.frame)) { scr = s; break; }
    }
    NSRect vf = scr.visibleFrame;
    CGFloat w = 460, h = 260;
    CGFloat x = mouseAX.x + 24, y = primaryH() - mouseAX.y - 24 - h;
    if (x + w > NSMaxX(vf)) x = mouseAX.x - 24 - w;
    if (y < NSMinY(vf)) y = primaryH() - mouseAX.y + 24;
    [gInfoPanel setFrame:NSMakeRect(x, y, w, h) display:YES];
    [gInfoPanel orderFrontRegardless];
}

static void inspectTick(void) {
    NSPoint m = [NSEvent mouseLocation];
    NSPoint ax = NSMakePoint(m.x, primaryH() - m.y);
    AXUIElementRef sys = AXUIElementCreateSystemWide();
    AXUIElementRef el = NULL;
    AXError e = AXUIElementCopyElementAtPosition(sys, ax.x, ax.y, &el);
    CFRelease(sys);
    if (e != kAXErrorSuccess || !el) {
        showInfo([NSString stringWithFormat:@"鼠标下读不到元素（错误 %d）\n\n再按 ⌃⌥I 记录并退出", (int)e], ax);
        [gHiPanel orderOut:nil];
        return;
    }
    pid_t pid = 0;
    AXUIElementGetPid(el, &pid);
    if (pid == getpid()) { CFRelease(el); return; } // 自己的窗口
    if (gCurrent && CFEqual(gCurrent, el)) { CFRelease(el); return; }
    if (gCurrent) CFRelease(gCurrent);
    gCurrent = el;

    CGRect r;
    if (rectOf(el, &r) && r.size.width > 0 && r.size.height > 0) {
        [gHiPanel setFrame:NSMakeRect(r.origin.x, primaryH() - r.origin.y - r.size.height, r.size.width, r.size.height) display:YES];
        [gHiPanel orderFrontRegardless];
    } else {
        [gHiPanel orderOut:nil];
    }
    showInfo([describe(el) stringByAppendingString:@"\n再按 ⌃⌥I 记录到文件并退出"], ax);
}

static void stopInspector(void) {
    [gTimer invalidate];
    gTimer = nil;
    [gHiPanel orderOut:nil];
    [gInfoPanel orderOut:nil];
    if (gCurrent) { CFRelease(gCurrent); gCurrent = NULL; }
    gActive = NO;
}

// 写报告：当前元素详情 + 子树 + 语泡视角的焦点输入框
static NSString *writeReport(void) {
    NSMutableString *r = [NSMutableString string];
    NSDateFormatter *df = [[NSDateFormatter alloc] init];
    df.dateFormat = @"yyyy-MM-dd HH:mm:ss";
    [r appendFormat:@"\n════════ %@ ════════\n", [df stringFromDate:[NSDate date]]];
    if (gCurrent) {
        [r appendString:describe(gCurrent)];
        [r appendString:@"\n── 往下的子树（最多 6 层 / 150 个）\n"];
        int budget = 150;
        subtree(gCurrent, 0, 6, r, &budget);
    } else {
        [r appendString:@"（鼠标下没有元素）\n"];
    }
    char *focused = ax_dump_focused();
    [r appendFormat:@"\n── 语泡视角：前台 App 的焦点元素的全部属性\n%s", focused ?: "  读不到焦点元素\n"];
    free(focused);

    NSString *path = [NSHomeDirectory() stringByAppendingPathComponent:@"Library/Logs/LingoBubble-inspect.txt"];
    NSFileHandle *h = [NSFileHandle fileHandleForWritingAtPath:path];
    if (!h) {
        [[NSFileManager defaultManager] createFileAtPath:path contents:nil attributes:@{NSFilePosixPermissions: @0600}];
        h = [NSFileHandle fileHandleForWritingAtPath:path];
    }
    [h seekToEndOfFile];
    [h writeData:[r dataUsingEncoding:NSUTF8StringEncoding]];
    [h closeFile];
    [NSPasteboard.generalPasteboard clearContents];
    [NSPasteboard.generalPasteboard setString:r forType:NSPasteboardTypeString];
    return path;
}

void inspector_toggle(void) {
    dispatch_block_t b = ^{
        if (!gActive) {
            buildPanels();
            gActive = YES;
            gTimer = [NSTimer scheduledTimerWithTimeInterval:0.1 repeats:YES block:^(NSTimer *t) { inspectTick(); }];
            inspectTick();
            return;
        }
        NSString *path = writeReport();
        gInfoText.string = [NSString stringWithFormat:@"已记录到 %@\n并复制到剪贴板", [path stringByAbbreviatingWithTildeInPath]];
        [gTimer invalidate];
        gTimer = nil;
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(1.5 * NSEC_PER_SEC)), dispatch_get_main_queue(), ^{
            stopInspector();
        });
    };
    if ([NSThread isMainThread]) b();
    else dispatch_async(dispatch_get_main_queue(), b);
}
