#import "ax_darwin.h"
#import <Cocoa/Cocoa.h>
#import <Carbon/Carbon.h>
#import <ApplicationServices/ApplicationServices.h>
#include <stdlib.h>
#include <string.h>

// 超过这个长度就不读全文，只取光标附近一段（UTF-16 码元）。
#define AX_FULL_READ_MAX 4000
#define AX_WINDOW_BEFORE 1000
#define AX_WINDOW_AFTER  200

// 单次 AX 调用最多等多久（秒）。默认 6 秒，目标 App 卡住时会拖住整个轮询。
#define AX_TIMEOUT 0.25f

static char *cfToUTF8(CFStringRef s) {
    if (!s) return NULL;
    CFIndex maxLen = CFStringGetMaximumSizeForEncoding(CFStringGetLength(s), kCFStringEncodingUTF8) + 1;
    if (maxLen <= 0) return strdup("");
    char *buf = (char *)malloc((size_t)maxLen);
    if (!buf) return NULL;
    if (!CFStringGetCString(s, buf, maxLen, kCFStringEncodingUTF8)) {
        free(buf);
        return NULL;
    }
    return buf;
}

static char *nsToUTF8(NSString *s) {
    return s ? strdup([s UTF8String]) : strdup("");
}

static CFTypeRef copyAttr(AXUIElementRef el, CFStringRef name) {
    CFTypeRef v = NULL;
    if (AXUIElementCopyAttributeValue(el, name, &v) == kAXErrorSuccess) return v;
    return NULL;
}

static CFTypeRef copyParamAttr(AXUIElementRef el, CFStringRef name, CFTypeRef param) {
    CFTypeRef v = NULL;
    if (AXUIElementCopyParameterizedAttributeValue(el, name, param, &v) == kAXErrorSuccess) return v;
    return NULL;
}

static int isAXElement(CFTypeRef v) {
    return v && CFGetTypeID(v) == AXUIElementGetTypeID();
}

static char *copyStringAttr(AXUIElementRef el, CFStringRef name) {
    CFTypeRef v = copyAttr(el, name);
    char *r = NULL;
    if (v && CFGetTypeID(v) == CFStringGetTypeID()) r = cfToUTF8((CFStringRef)v);
    if (v) CFRelease(v);
    return r;
}

// 把 AXValue（字符串或富文本）转成 CFString，返回 +1 引用。
static CFStringRef copyAsString(CFTypeRef v) {
    if (!v) return NULL;
    if (CFGetTypeID(v) == CFStringGetTypeID()) return (CFStringRef)CFRetain(v);
    if (CFGetTypeID(v) == CFAttributedStringGetTypeID()) {
        CFStringRef s = CFAttributedStringGetString((CFAttributedStringRef)v);
        return s ? (CFStringRef)CFRetain(s) : NULL;
    }
    return NULL;
}

static void setGlobalTimeoutOnce(void) {
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        // 设在 system-wide 元素上，对所有 AX 元素生效。
        AXUIElementRef sys = AXUIElementCreateSystemWide();
        if (sys) {
            AXUIElementSetMessagingTimeout(sys, AX_TIMEOUT);
            CFRelease(sys);
        }
    });
}

// 有的 App（微信等）默认不公开无障碍信息，要辅助软件主动要求才打开。
// 完全读不到焦点元素时对这个进程设一次 AXManualAccessibility（Electron）和 AXEnhancedUserInterface（VoiceOver 用的那个），
// 后者可能让窗口动画变慢，所以只在读不到时设、每个进程只设一次。返回这次是否新设了。
static BOOL requestAccessibilityTree(pid_t pid) {
    static NSMutableSet<NSNumber *> *asked;
    if (!asked) asked = [NSMutableSet set];
    if ([asked containsObject:@(pid)]) return NO;
    [asked addObject:@(pid)];
    AXUIElementRef app = AXUIElementCreateApplication(pid);
    if (!app) return NO;
    AXUIElementSetAttributeValue(app, CFSTR("AXManualAccessibility"), kCFBooleanTrue);
    AXUIElementSetAttributeValue(app, CFSTR("AXEnhancedUserInterface"), kCFBooleanTrue);
    CFRelease(app);
    usleep(150000); // 给 App 一点时间建无障碍树
    NSLog(@"[lingo] 进程 %d 读不到焦点元素，已请求打开无障碍信息", pid);
    return YES;
}

// isTextRole：常见的文本输入角色。
static int isTextRole(const char *role) {
    return role && (strcmp(role, "AXTextField") == 0 || strcmp(role, "AXTextArea") == 0 ||
                    strcmp(role, "AXComboBox") == 0 || strcmp(role, "AXSearchField") == 0);
}

// 在元素树里找带 AXFocused=true 的元素（有的 App 不报 AXFocusedUIElement，但子元素带聚焦标记）。
// 广度优先，最多看 limit 个元素，免得大窗口卡住轮询。
static AXUIElementRef copyFocusedDescendant(AXUIElementRef root, int limit) {
    NSMutableArray *queue = [NSMutableArray arrayWithObject:(__bridge id)root];
    int seen = 0;
    while (queue.count && seen < limit) {
        AXUIElementRef el = (__bridge AXUIElementRef)queue.firstObject;
        CFRetain(el);
        [queue removeObjectAtIndex:0];
        seen++;
        CFTypeRef f = copyAttr(el, kAXFocusedAttribute);
        BOOL focused = f && CFGetTypeID(f) == CFBooleanGetTypeID() && CFBooleanGetValue((CFBooleanRef)f);
        if (f) CFRelease(f);
        if (focused && el != root) return el; // +1
        CFTypeRef kids = copyAttr(el, kAXChildrenAttribute);
        if (kids && CFGetTypeID(kids) == CFArrayGetTypeID()) {
            for (id k in (__bridge NSArray *)kids) [queue addObject:k];
        }
        if (kids) CFRelease(kids);
        CFRelease(el);
    }
    return NULL;
}

// 有的 App 不报焦点元素，但输入框带固定的无障碍标识（AXIdentifier）。
// 微信 4.x：聊天输入框是 AXTextArea，标识 chat_input_field（TextWarden 的做法；wechat-bridge-mac 也证实输入框可读写）。
static NSArray<NSString *> *knownComposerIDs(void) {
    return @[@"chat_input_field"];
}

static AXUIElementRef copyByIdentifier(AXUIElementRef root, NSArray<NSString *> *ids, int limit) {
    NSMutableArray *queue = [NSMutableArray arrayWithObject:(__bridge id)root];
    int seen = 0;
    while (queue.count && seen < limit) {
        AXUIElementRef el = (__bridge AXUIElementRef)queue.firstObject;
        CFRetain(el);
        [queue removeObjectAtIndex:0];
        seen++;
        char *ident = copyStringAttr(el, CFSTR("AXIdentifier"));
        BOOL hit = ident && [ids containsObject:[NSString stringWithUTF8String:ident]];
        free(ident);
        if (hit) return el; // +1
        CFTypeRef kids = copyAttr(el, kAXChildrenAttribute);
        if (kids && CFGetTypeID(kids) == CFArrayGetTypeID()) {
            for (id k in (__bridge NSArray *)kids) [queue addObject:k];
        }
        if (kids) CFRelease(kids);
        CFRelease(el);
    }
    return NULL;
}

// copyKnownComposer：在焦点窗口里按标识找输入框。找到的元素按进程缓存，下次先验证还在不在；
// 找不到时每个进程 2 秒内不重找，免得每 200ms 遍历整棵树。
static AXUIElementRef copyKnownComposer(AXUIElementRef app, pid_t pid) {
    static AXUIElementRef cached;
    static pid_t cachedPid;
    static NSMutableDictionary<NSNumber *, NSDate *> *missAt;
    if (!missAt) missAt = [NSMutableDictionary dictionary];

    if (cached && cachedPid == pid) {
        CFTypeRef role = copyAttr(cached, kAXRoleAttribute);
        CFTypeRef win = copyAttr(cached, kAXWindowAttribute);
        CFTypeRef fwin = copyAttr(app, kAXFocusedWindowAttribute);
        BOOL alive = role != NULL && (!fwin || !win || CFEqual(win, fwin));
        if (role) CFRelease(role);
        if (win) CFRelease(win);
        if (fwin) CFRelease(fwin);
        if (alive) return (AXUIElementRef)CFRetain(cached);
        CFRelease(cached);
        cached = NULL;
    }
    NSDate *last = missAt[@(pid)];
    if (last && -[last timeIntervalSinceNow] < 2.0) return NULL;

    // 从整个 App 往下找（不只焦点窗口：报出来的焦点窗口可能只是个空壳，聊天内容在别的窗口里）
    AXUIElementRef found = copyByIdentifier(app, knownComposerIDs(), 4000);
    if (!found) {
        missAt[@(pid)] = [NSDate date];
        return NULL;
    }
    if (cached) CFRelease(cached);
    cached = (AXUIElementRef)CFRetain(found);
    cachedPid = pid;
    return found;
}

static AXUIElementRef copyFocusedElement(pid_t pid) {
    AXUIElementRef app = AXUIElementCreateApplication(pid);
    if (!app) return NULL;
    AXUIElementSetMessagingTimeout(app, AX_TIMEOUT);

    AXUIElementRef elem = NULL;
    CFTypeRef v = copyAttr(app, kAXFocusedUIElementAttribute);
    if (isAXElement(v)) {
        elem = (AXUIElementRef)v;
    } else {
        if (v) CFRelease(v);
        CFTypeRef winv = copyAttr(app, kAXFocusedWindowAttribute);
        if (isAXElement(winv)) {
            CFTypeRef ev = copyAttr((AXUIElementRef)winv, kAXFocusedUIElementAttribute);
            if (isAXElement(ev)) elem = (AXUIElementRef)ev;
            else if (ev) CFRelease(ev);
        }
        if (winv) CFRelease(winv);
    }
    // 兜底 1：问系统全局的焦点（不经过 App 自己），属于这个进程才用
    if (!elem) {
        AXUIElementRef sys = AXUIElementCreateSystemWide();
        CFTypeRef sv = sys ? copyAttr(sys, kAXFocusedUIElementAttribute) : NULL;
        if (sys) CFRelease(sys);
        pid_t owner = 0;
        if (isAXElement(sv) && AXUIElementGetPid((AXUIElementRef)sv, &owner) == kAXErrorSuccess && owner == pid) {
            elem = (AXUIElementRef)sv;
        } else if (sv) {
            CFRelease(sv);
        }
    }
    // 兜底 2：按已知的输入框标识找（缓存，见 copyKnownComposer）
    if (!elem) elem = copyKnownComposer(app, pid);
    // 兜底 3：在焦点窗口里找带聚焦标记的元素
    if (!elem) {
        CFTypeRef winv = copyAttr(app, kAXFocusedWindowAttribute);
        if (!isAXElement(winv)) {
            if (winv) CFRelease(winv);
            winv = copyAttr(app, kAXMainWindowAttribute);
        }
        if (isAXElement(winv)) elem = copyFocusedDescendant((AXUIElementRef)winv, 400);
        if (winv) CFRelease(winv);
    }
    CFRelease(app);
    return elem;
}

// 诊断：App 的无障碍树长什么样（焦点窗口往下几层的角色和数量），排查读不到焦点元素的 App 用。
static void dumpTree(AXUIElementRef el, int depth, int maxDepth, NSMutableString *out, int *budget) {
    if (depth > maxDepth || *budget <= 0) return;
    (*budget)--;
    char *role = copyStringAttr(el, kAXRoleAttribute);
    char *sub = copyStringAttr(el, kAXSubroleAttribute);
    CFTypeRef f = copyAttr(el, kAXFocusedAttribute);
    BOOL focused = f && CFGetTypeID(f) == CFBooleanGetTypeID() && CFBooleanGetValue((CFBooleanRef)f);
    if (f) CFRelease(f);
    CFTypeRef kids = copyAttr(el, kAXChildrenAttribute);
    long n = (kids && CFGetTypeID(kids) == CFArrayGetTypeID()) ? (long)CFArrayGetCount((CFArrayRef)kids) : 0;
    char *ident = copyStringAttr(el, CFSTR("AXIdentifier"));
    char *title = copyStringAttr(el, kAXTitleAttribute);
    [out appendFormat:@"%*s%s%s%s%s%s%s%s%s%s（%ld 个子元素）\n", depth * 2, "", role ?: "?", sub ? "/" : "", sub ?: "",
        ident && ident[0] ? " #" : "", ident && ident[0] ? ident : "",
        title && title[0] ? " 「" : "", title && title[0] ? title : "", title && title[0] ? "」" : "",
        focused ? " [聚焦]" : "", n];
    free(role);
    free(sub);
    free(ident);
    free(title);
    if (n > 0) {
        for (id k in (__bridge NSArray *)kids) dumpTree((__bridge AXUIElementRef)k, depth + 1, maxDepth, out, budget);
    }
    if (kids) CFRelease(kids);
}

char *ax_dump_app(int pid) {
    @autoreleasepool {
        AXUIElementRef app = AXUIElementCreateApplication((pid_t)pid);
        if (!app) return NULL;
        NSMutableString *out = [NSMutableString string];
        CFArrayRef names = NULL;
        if (AXUIElementCopyAttributeNames(app, &names) == kAXErrorSuccess && names) {
            [out appendFormat:@"  App 属性：%@\n", [(__bridge NSArray *)names componentsJoinedByString:@" "]];
            CFRelease(names);
        } else {
            [out appendString:@"  App 属性：读不到\n"];
        }
        // 所有窗口都打（焦点窗口可能是空壳）；同时标出哪个是焦点窗口
        CFTypeRef fwin = copyAttr(app, kAXFocusedWindowAttribute);
        CFTypeRef wins = copyAttr(app, kAXWindowsAttribute);
        if (wins && CFGetTypeID(wins) == CFArrayGetTypeID()) {
            NSArray *arr = (__bridge NSArray *)wins;
            [out appendFormat:@"  共 %ld 个窗口\n", (long)arr.count];
            for (id w in arr) {
                BOOL isFocused = fwin && CFEqual((__bridge CFTypeRef)w, fwin);
                char *t = copyStringAttr((__bridge AXUIElementRef)w, kAXTitleAttribute);
                [out appendFormat:@"  ── 窗口「%s」%@\n", t ?: "", isFocused ? @"（焦点）" : @""];
                free(t);
                int budget = 200;
                dumpTree((__bridge AXUIElementRef)w, 1, 12, out, &budget);
            }
        } else {
            [out appendString:@"  AXWindows 读不到\n"];
        }
        if (wins) CFRelease(wins);
        if (fwin) CFRelease(fwin);
        CFRelease(app);
        return strdup(out.UTF8String);
    }
}

// 查某段文本的屏幕矩形（AX 坐标）。
static int boundsForRange(AXUIElementRef el, CFIndex loc, CFIndex len, CGRect *out) {
    CFRange r = CFRangeMake(loc, len);
    AXValueRef param = AXValueCreate(kAXValueTypeCFRange, &r);
    if (!param) return 0;
    CFTypeRef v = copyParamAttr(el, kAXBoundsForRangeParameterizedAttribute, param);
    CFRelease(param);
    int ok = 0;
    if (v && CFGetTypeID(v) == AXValueGetTypeID()) {
        CGRect rect;
        if (AXValueGetValue((AXValueRef)v, kAXValueTypeCGRect, &rect) && rect.size.height > 0 &&
            !(rect.origin.x == 0 && rect.origin.y == 0)) {
            *out = rect;
            ok = 1;
        }
    }
    if (v) CFRelease(v);
    return ok;
}

// TIS 在新系统上只能在主线程调用。
// 0.5s 内复用上次的结果：查询要切到主线程，每 200ms 问一次没必要（切输入法时最多慢半秒）。
static int currentInputSourceIsCJK(void) {
    static CFAbsoluteTime lastAt;
    static int lastCJK;
    CFAbsoluteTime now = CFAbsoluteTimeGetCurrent();
    if (now - lastAt < 0.5) return lastCJK;
    __block int cjk = 0;
    void (^query)(void) = ^{
        TISInputSourceRef src = TISCopyCurrentKeyboardInputSource();
        if (!src) return;
        CFArrayRef langs = (CFArrayRef)TISGetInputSourceProperty(src, kTISPropertyInputSourceLanguages);
        if (langs && CFArrayGetCount(langs) > 0) {
            CFStringRef lang = (CFStringRef)CFArrayGetValueAtIndex(langs, 0);
            if (lang && (CFStringHasPrefix(lang, CFSTR("zh")) ||
                         CFStringHasPrefix(lang, CFSTR("ja")) ||
                         CFStringHasPrefix(lang, CFSTR("ko")))) {
                cjk = 1;
            }
        }
        CFRelease(src);
    };
    if ([NSThread isMainThread]) query();
    else dispatch_sync(dispatch_get_main_queue(), query);
    lastAt = now;
    lastCJK = cjk;
    return cjk;
}

int ax_is_trusted(void) {
    return AXIsProcessTrusted() ? 1 : 0;
}

void ax_request_trust(void) {
    NSDictionary *opts = @{(__bridge NSString *)kAXTrustedCheckOptionPrompt: @YES};
    AXIsProcessTrustedWithOptions((__bridge CFDictionaryRef)opts);
}

void ax_read_focused(AxField *out) {
    memset(out, 0, sizeof(AxField));
    out->caretLoc = -1;
    out->caretLen = -1;

    // 从 Go 的后台线程调用，没有现成的 autorelease pool。
    @autoreleasepool {
        setGlobalTimeoutOnce();

        NSRunningApplication *front = [[NSWorkspace sharedWorkspace] frontmostApplication];
        if (!front) { out->err = -2; return; }
        if ([front processIdentifier] == getpid()) { out->err = -4; return; }
        // 先填前台 App：读不到输入框时也要知道在哪个 App 里（菜单和 ⌃⌥E 要用）。
        out->pid = (int)[front processIdentifier];
        out->appName = nsToUTF8([front localizedName]);
        out->bundleID = nsToUTF8([front bundleIdentifier]);

        AXUIElementRef elem = copyFocusedElement([front processIdentifier]);
        if (!elem && requestAccessibilityTree([front processIdentifier])) {
            elem = copyFocusedElement([front processIdentifier]); // 刚打开无障碍信息，再试一次
        }
        if (!elem) { out->err = -1; return; }

        // App 信息取焦点元素所属进程，而不是前台 App（两者可能不同）。
        pid_t pid = 0;
        AXUIElementGetPid(elem, &pid);
        if (pid != 0 && pid != [front processIdentifier]) {
            out->pid = (int)pid;
            NSRunningApplication *owner = [NSRunningApplication runningApplicationWithProcessIdentifier:pid];
            if (owner) {
                free(out->appName);
                free(out->bundleID);
                out->appName = nsToUTF8([owner localizedName]);
                out->bundleID = nsToUTF8([owner bundleIdentifier]);
            }
        }

        out->role = copyStringAttr(elem, kAXRoleAttribute);
        out->subrole = copyStringAttr(elem, kAXSubroleAttribute);
        out->title = copyStringAttr(elem, kAXTitleAttribute);

        CFTypeRef v;
        if ((v = copyAttr(elem, kAXSelectedTextRangeAttribute))) {
            if (CFGetTypeID(v) == AXValueGetTypeID()) {
                CFRange r;
                if (AXValueGetValue((AXValueRef)v, kAXValueTypeCFRange, &r)) {
                    out->caretLoc = (int)r.location;
                    out->caretLen = (int)r.length;
                }
            }
            CFRelease(v);
        }

        // 明确是文本框、却读不到光标（旧版飞书 7.4x 的 AXTextArea 不报 AXSelectedTextRange）：光标记成 0，
        // 后面的占位判断照常做，主循环按「光标不可信 → 当作在正文末尾」处理（和新版飞书光标永远报 0 一样）。
        if (out->caretLoc < 0 && isTextRole(out->role)) {
            out->caretLoc = 0;
            out->caretLen = 0;
        }

        // 文本：先问总长度，长文本只取光标附近一段，避免每 200ms 搬一整篇文档。
        CFIndex total = -1;
        if ((v = copyAttr(elem, kAXNumberOfCharactersAttribute))) {
            if (CFGetTypeID(v) == CFNumberGetTypeID()) CFNumberGetValue((CFNumberRef)v, kCFNumberCFIndexType, &total);
            CFRelease(v);
        }
        int gotValue = 0;
        if (total > AX_FULL_READ_MAX && out->caretLoc >= 0) {
            CFIndex start = out->caretLoc > AX_WINDOW_BEFORE ? out->caretLoc - AX_WINDOW_BEFORE : 0;
            CFIndex end = out->caretLoc + AX_WINDOW_AFTER;
            if (end > total) end = total;
            CFRange r = CFRangeMake(start, end - start);
            AXValueRef param = AXValueCreate(kAXValueTypeCFRange, &r);
            if (param) {
                CFTypeRef sv = copyParamAttr(elem, kAXStringForRangeParameterizedAttribute, param);
                CFStringRef s = copyAsString(sv);
                if (s) {
                    out->value = cfToUTF8(s);
                    out->valueBase = (int)start;
                    out->valueLen = (int)total;
                    gotValue = 1;
                    CFRelease(s);
                }
                if (sv) CFRelease(sv);
                CFRelease(param);
            }
        }
        if (!gotValue && (v = copyAttr(elem, kAXValueAttribute))) {
            CFStringRef s = copyAsString(v);
            if (s) {
                out->value = cfToUTF8(s);
                out->valueBase = 0;
                out->valueLen = (int)CFStringGetLength(s);
                CFRelease(s);
            }
            CFRelease(v);
        }

        CFTypeRef pv = copyAttr(elem, kAXPositionAttribute);
        CFTypeRef sv = copyAttr(elem, kAXSizeAttribute);
        if (pv && sv && CFGetTypeID(pv) == AXValueGetTypeID() && CFGetTypeID(sv) == AXValueGetTypeID()) {
            CGPoint p; CGSize s;
            if (AXValueGetValue((AXValueRef)pv, kAXValueTypeCGPoint, &p) &&
                AXValueGetValue((AXValueRef)sv, kAXValueTypeCGSize, &s)) {
                out->x = p.x; out->y = p.y; out->w = s.width; out->h = s.height;
                out->hasRect = 1;
            }
        }
        if (pv) CFRelease(pv);
        if (sv) CFRelease(sv);

        // 光标矩形：长度 0 的区间很多 App 返回空，退而取光标前/后一个字符。
        if (out->caretLoc >= 0) {
            CGRect cr;
            int ok = boundsForRange(elem, out->caretLoc, 0, &cr);
            if (!ok && out->caretLoc > 0) {
                ok = boundsForRange(elem, out->caretLoc - 1, 1, &cr);
                if (ok) { cr.origin.x += cr.size.width; cr.size.width = 0; }
            }
            if (!ok && out->valueLen > out->caretLoc) ok = boundsForRange(elem, out->caretLoc, 1, &cr);
            if (ok) {
                out->hasCaretRect = 1;
                out->cx = cr.origin.x; out->cy = cr.origin.y;
                out->cw = cr.size.width; out->ch = cr.size.height;
            }
        }

        // 占位提示：有些 App（多见 Electron / 网页）把输入框的占位文字当成值报出来，
        // 气泡会把「发送给 xx 群」当成用户写的话去翻译。光标在开头时，满足任一条就当作空：
        // 字符数报 0、值等于 AXPlaceholderValue、值等于标题或描述（有的 Electron App 把占位放在标题里）。
        if (out->value && out->value[0] && out->caretLoc == 0 && out->caretLen <= 0) {
            int placeholder = (total == 0);
            const CFStringRef keys[] = {CFSTR("AXPlaceholderValue"), kAXDescriptionAttribute};
            for (int i = 0; i < 2 && !placeholder; i++) {
                char *p = copyStringAttr(elem, keys[i]);
                if (p && strcmp(p, out->value) == 0) placeholder = 1;
                free(p);
            }
            if (!placeholder && out->title && strcmp(out->title, out->value) == 0) placeholder = 1;
            // 飞书（Chromium 富文本）：占位文字就是编辑区里的内容，后面跟几行零宽空格。实测：
            //   占位："发送给 xx 群\n\u200b\n\u200b\n\u200b"（第一行本身没有零宽字符）
            //   打字："i has a apple\u200b\n\u200b\n\u200b"（第一行末尾紧跟零宽空格）
            // 飞书的光标永远报 0，所以光靠「光标在开头」分不出来，要看第一行有没有零宽字符。
            if (!placeholder) {
                NSString *val = [NSString stringWithUTF8String:out->value];
                NSRange nl = [val rangeOfString:@"\n"];
                NSCharacterSet *zw = [NSCharacterSet characterSetWithCharactersInString:@"\u200b\ufeff\u2060"];
                if (nl.location != NSNotFound) {
                    NSString *first = [val substringToIndex:nl.location];
                    NSString *rest = [val substringFromIndex:nl.location];
                    NSCharacterSet *junk = [NSCharacterSet characterSetWithCharactersInString:@"\n\r \t\u200b\ufeff\u2060"];
                    if ([first rangeOfCharacterFromSet:zw].location == NSNotFound &&
                        [rest rangeOfString:@"\u200b"].location != NSNotFound &&
                        [rest stringByTrimmingCharactersInSet:junk].length == 0) {
                        placeholder = 1;
                    }
                }
            }
            if (placeholder) {
                out->placeholder = 1;
                out->rawValue = strdup(out->value);
                out->value[0] = 0;
                out->valueLen = 0;
                out->valueBase = 0;
            }
        }

        if (out->subrole && strcmp(out->subrole, "AXSecureTextField") == 0) out->secure = 1;
        out->secureInput = IsSecureEventInputEnabled() ? 1 : 0;

        // 可编辑：常见文本角色，或值可写；两者都要求能读到光标。
        // 只看"值可写"会把整张网页（AXWebArea，读不到光标）也算进来。
        Boolean settable = false;
        AXUIElementIsAttributeSettable(elem, kAXValueAttribute, &settable);
        int roleEditable = isTextRole(out->role);
        out->editable = ((roleEditable || settable) && out->caretLoc >= 0) ? 1 : 0;

        CFRelease(elem);

        if (out->editable && !out->secure) out->imeCJK = currentInputSourceIsCJK();
    }
}

void ax_free_field(AxField *out) {
    if (!out) return;
    free(out->appName);  out->appName = NULL;
    free(out->bundleID); out->bundleID = NULL;
    free(out->role);     out->role = NULL;
    free(out->subrole);  out->subrole = NULL;
    free(out->title);    out->title = NULL;
    free(out->value);    out->value = NULL;
    free(out->rawValue); out->rawValue = NULL;
}

// ── 采纳：替换输入框里的一段文字 ─────────────────────────────

// 读 [loc, loc+len) 的文字；参数化属性不支持时退回读全文再截取。
static NSString *stringInRange(AXUIElementRef el, CFRange r) {
    AXValueRef param = AXValueCreate(kAXValueTypeCFRange, &r);
    NSString *out = nil;
    if (param) {
        CFTypeRef v = copyParamAttr(el, kAXStringForRangeParameterizedAttribute, param);
        CFStringRef s = copyAsString(v);
        if (s) out = (__bridge_transfer NSString *)s;
        if (v) CFRelease(v);
        CFRelease(param);
    }
    if (out) return out;
    CFTypeRef v = copyAttr(el, kAXValueAttribute);
    CFStringRef s = copyAsString(v);
    if (v) CFRelease(v);
    if (!s) return nil;
    NSString *all = (__bridge_transfer NSString *)s;
    if (r.location < 0 || r.location + r.length > (CFIndex)all.length) return nil;
    return [all substringWithRange:NSMakeRange(r.location, r.length)];
}

// 只用「按位置取字」读 [loc, loc+len)，不退回读全文截取：两者的计数方式可能不一样（见 relocate）。
static NSString *strictStringInRange(AXUIElementRef el, CFRange r) {
    AXValueRef param = AXValueCreate(kAXValueTypeCFRange, &r);
    if (!param) return nil;
    CFTypeRef v = copyParamAttr(el, kAXStringForRangeParameterizedAttribute, param);
    CFRelease(param);
    CFStringRef s = copyAsString(v);
    if (v) CFRelease(v);
    return s ? (__bridge_transfer NSString *)s : nil;
}

// relocate：按位置读到的不是预期的文字时，在附近找它，返回离 loc 最近的位置（找不到 -1）。
// 有的编辑器读全文和按位置取字的计数方式不一样：飞书按位置取字时不计段落之间的换行，
// 第 n 段的位置会比全文里算出来的大 n-1。全程只用按位置取字，位置才和替换时一致。
static CFIndex relocate(AXUIElementRef el, CFIndex loc, CFIndex len, NSString *expect) {
    if (expect.length == 0) return -1;
    const CFIndex pad = 200;
    CFIndex a = loc > pad ? loc - pad : 0;
    CFIndex hi = loc + len + pad;
    NSString *win = strictStringInRange(el, CFRangeMake(a, hi - a));
    if (!win) {
        // 超出了按位置取字的总长：二分找出能取到的最远处
        CFIndex lo = a;
        while (lo < hi) {
            CFIndex mid = lo + (hi - lo + 1) / 2;
            if (strictStringInRange(el, CFRangeMake(a, mid - a))) lo = mid; else hi = mid - 1;
        }
        if (lo <= a) return -1;
        win = strictStringInRange(el, CFRangeMake(a, lo - a));
        if (!win) return -1;
    }
    CFIndex best = -1, bestD = LONG_MAX;
    NSRange search = NSMakeRange(0, win.length);
    for (;;) {
        NSRange f = [win rangeOfString:expect options:0 range:search];
        if (f.location == NSNotFound) break;
        CFIndex p = a + (CFIndex)f.location, d = labs(p - loc);
        if (d < bestD) { best = p; bestD = d; }
        search.location = f.location + 1;
        search.length = win.length - search.location;
    }
    return best;
}

static BOOL setRange(AXUIElementRef el, CFIndex loc, CFIndex len) {
    CFRange r = CFRangeMake(loc, len);
    AXValueRef v = AXValueCreate(kAXValueTypeCFRange, &r);
    if (!v) return NO;
    AXError e = AXUIElementSetAttributeValue(el, kAXSelectedTextRangeAttribute, v);
    CFRelease(v);
    return e == kAXErrorSuccess;
}

static NSArray<NSPasteboardItem *> *snapshotPasteboard(NSPasteboard *pb);

static void pasteText(NSString *text);

// 剪贴板粘贴：先备份剪贴板，贴完 0.5s 后恢复（期间用户自己又复制了就不覆盖）。
static void pasteText(NSString *text) {
    NSPasteboard *pb = NSPasteboard.generalPasteboard;
    NSMutableArray<NSPasteboardItem *> *saved = [NSMutableArray array];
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
    NSInteger mine = pb.changeCount;

    // ⌘V：显式只带 ⌘，避免用户还按着 ⌥（⌥↩ 触发时）变成别的组合键。
    CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateCombinedSessionState);
    CGEventRef down = CGEventCreateKeyboardEvent(src, (CGKeyCode)kVK_ANSI_V, true);
    CGEventRef up = CGEventCreateKeyboardEvent(src, (CGKeyCode)kVK_ANSI_V, false);
    CGEventSetFlags(down, kCGEventFlagMaskCommand);
    CGEventSetFlags(up, kCGEventFlagMaskCommand);
    CGEventPost(kCGHIDEventTap, down);
    CGEventPost(kCGHIDEventTap, up);
    CFRelease(down);
    CFRelease(up);
    if (src) CFRelease(src);

    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(0.5 * NSEC_PER_SEC)), dispatch_get_main_queue(), ^{
        if (pb.changeCount != mine) return;
        [pb clearContents];
        if (saved.count) [pb writeObjects:saved];
    });
}

int ax_replace(int pid, int loc, int len, const char *expectC, const char *textC) {
    @autoreleasepool {
        setGlobalTimeoutOnce();
        NSRunningApplication *front = [[NSWorkspace sharedWorkspace] frontmostApplication];
        if (!front) return -1;
        AXUIElementRef el = copyFocusedElement([front processIdentifier]);
        if (!el) return -1;
        pid_t owner = 0;
        AXUIElementGetPid(el, &owner);
        if ((int)owner != pid) { CFRelease(el); return -1; }

        NSString *expect = [NSString stringWithUTF8String:expectC] ?: @"";
        NSString *text = [NSString stringWithUTF8String:textC] ?: @"";
        CFRange r = CFRangeMake(loc, len);
        // 支持「按位置取字」的输入框：核对、选中、读回全程只用它（选中用的也是这套计数）。
        // 不能退回读全文截取：飞书两者差了段落间的换行，退回去会「核对通过」却选中别处。
        BOOL strict = strictStringInRange(el, CFRangeMake(0, 0)) != nil;
        NSString *(^readRange)(CFRange) = ^NSString *(CFRange rr) {
            return strict ? strictStringInRange(el, rr) : stringInRange(el, rr);
        };

        NSString *cur = readRange(r);
        if (![cur isEqualToString:expect]) {
            CFIndex fixed = strict ? relocate(el, loc, len, expect) : -1;
            if (fixed < 0) {
                NSLog(@"[lingo] 替换核对失败：位置 %d+%d 读到 %@（预期 %@），附近也找不到", loc, len,
                      cur ? [NSString stringWithFormat:@"\"%@\"", cur] : @"(读不到)", expect);
                CFRelease(el);
                return -2;
            }
            r = CFRangeMake(fixed, len);
            if (![strictStringInRange(el, r) isEqualToString:expect]) { CFRelease(el); return -2; }
            NSLog(@"[lingo] 替换位置校正：%d → %ld", loc, (long)fixed);
            loc = (int)fixed;
        }
        if (!setRange(el, loc, len)) { CFRelease(el); return -3; }

        // 1) 直接替换选中内容：NSTextView 等原生控件能进撤销栈。
        AXError e = AXUIElementSetAttributeValue(el, kAXSelectedTextAttribute, (__bridge CFStringRef)text);
        if (e == kAXErrorSuccess) {
            NSString *after = readRange(CFRangeMake(loc, (CFIndex)text.length));
            if ([after isEqualToString:text]) {
                setRange(el, loc + (CFIndex)text.length, 0);
                CFRelease(el);
                return 0;
            }
            // 报成功但没生效（Chromium 常见）：原文还在就改用粘贴，否则状态不明，不再动。
            NSString *still = readRange(r);
            if (![still isEqualToString:expect]) { CFRelease(el); return -4; }
            setRange(el, loc, len);
        }

        // 2) 剪贴板粘贴（不用模拟逐字键入：中文输入法开着时按键会被输入法截走）。
        CFRelease(el);
        if ([NSThread isMainThread]) pasteText(text);
        else dispatch_sync(dispatch_get_main_queue(), ^{ pasteText(text); });
        return 1;
    }
}

// ── 诊断：把焦点输入框的全部属性写成文本（排查占位提示等兼容问题用）──────────

char *ax_dump_focused(void) {
    @autoreleasepool {
        setGlobalTimeoutOnce();
        NSRunningApplication *front = [[NSWorkspace sharedWorkspace] frontmostApplication];
        if (!front) return NULL;
        AXUIElementRef el = copyFocusedElement([front processIdentifier]);
        if (!el) return NULL;
        NSMutableString *out = [NSMutableString string];
        CFArrayRef names = NULL;
        if (AXUIElementCopyAttributeNames(el, &names) == kAXErrorSuccess && names) {
            for (CFIndex i = 0; i < CFArrayGetCount(names); i++) {
                CFStringRef n = CFArrayGetValueAtIndex(names, i);
                CFTypeRef v = copyAttr(el, n);
                NSString *desc = @"(读不到)";
                if (v) {
                    if (CFGetTypeID(v) == AXUIElementGetTypeID()) {
                        CFTypeRef role = copyAttr((AXUIElementRef)v, kAXRoleAttribute);
                        desc = [NSString stringWithFormat:@"<元素 %@>", role ? (__bridge NSString *)role : @"?"];
                        if (role) CFRelease(role);
                    } else if (CFGetTypeID(v) == CFArrayGetTypeID()) {
                        // 字符串数组（如 AXDOMClassList）展开写，元素数组只写个数
                        NSArray *arr = (__bridge NSArray *)v;
                        NSMutableArray *strs = [NSMutableArray array];
                        for (id x in arr) if ([x isKindOfClass:[NSString class]]) [strs addObject:x];
                        desc = strs.count == arr.count && arr.count > 0
                            ? [NSString stringWithFormat:@"[%@]", [strs componentsJoinedByString:@", "]]
                            : [NSString stringWithFormat:@"<数组 %ld 项>", (long)arr.count];
                    } else {
                        CFStringRef d = CFCopyDescription(v);
                        desc = d ? (__bridge_transfer NSString *)d : @"?";
                    }
                    CFRelease(v);
                }
                desc = [desc stringByReplacingOccurrencesOfString:@"\n" withString:@" "];
                if (desc.length > 160) desc = [[desc substringToIndex:160] stringByAppendingString:@"…"];
                Boolean settable = false;
                AXUIElementIsAttributeSettable(el, n, &settable);
                [out appendFormat:@"  %@%@ = %@\n", (__bridge NSString *)n, settable ? @"（可写）" : @"", desc];
            }
            CFRelease(names);
        }
        CFArrayRef params = NULL;
        if (AXUIElementCopyParameterizedAttributeNames(el, &params) == kAXErrorSuccess && params) {
            [out appendFormat:@"  参数化属性：%@\n", [(__bridge NSArray *)params componentsJoinedByString:@" "]];
            CFRelease(params);
        }
        CFRelease(el);
        return strdup(out.UTF8String);
    }
}

// ── 划词：读选中的文字 ────────────────────────────────────

// Electron（飞书、钉钉等）默认不公开网页内容的无障碍信息，设 AXManualAccessibility 让它打开（别的 App 会忽略）。
// 每个进程设一次。划词时会设；启用的 App 里焦点不像输入框时也会设（ax_enable_web_accessibility），
// 不然没划过词的飞书读不到输入框，只看到整块网页区域。
static void enableManualAccessibility(pid_t pid) {
    static NSMutableSet<NSNumber *> *done;
    if (!done) done = [NSMutableSet set];
    if ([done containsObject:@(pid)]) return;
    [done addObject:@(pid)];
    AXUIElementRef app = AXUIElementCreateApplication(pid);
    if (app) {
        AXUIElementSetAttributeValue(app, CFSTR("AXManualAccessibility"), kCFBooleanTrue);
        CFRelease(app);
    }
}

// 网页内容（Safari / Chrome / Electron）的选区：普通的 AXSelectedText 读不到时，用文字标记读。
static NSString *selectedTextByMarker(AXUIElementRef el, CGRect *rect, int *hasRect) {
    CFTypeRef range = copyAttr(el, CFSTR("AXSelectedTextMarkerRange"));
    if (!range) return nil;
    NSString *text = nil;
    CFTypeRef v = copyParamAttr(el, CFSTR("AXStringForTextMarkerRange"), range);
    CFStringRef s = copyAsString(v);
    if (v) CFRelease(v);
    if (s) text = (__bridge_transfer NSString *)s;
    CFTypeRef b = copyParamAttr(el, CFSTR("AXBoundsForTextMarkerRange"), range);
    if (b && CFGetTypeID(b) == AXValueGetTypeID() && AXValueGetValue((AXValueRef)b, kAXValueTypeCGRect, rect) && rect->size.height > 0) {
        *hasRect = 1;
    }
    if (b) CFRelease(b);
    CFRelease(range);
    return text;
}

void ax_read_selection(AxSelection *out) {
    memset(out, 0, sizeof(AxSelection));
    @autoreleasepool {
        setGlobalTimeoutOnce();
        if (IsSecureEventInputEnabled()) { out->err = -5; return; }
        NSRunningApplication *front = [[NSWorkspace sharedWorkspace] frontmostApplication];
        if (!front) { out->err = -2; return; }
        if ([front processIdentifier] == getpid()) { out->err = -4; return; }
        out->appName = nsToUTF8([front localizedName]);
        out->bundleID = nsToUTF8([front bundleIdentifier]);
        enableManualAccessibility([front processIdentifier]);
        AXUIElementRef el = copyFocusedElement([front processIdentifier]);
        if (!el) { out->err = -1; return; }
        out->role = copyStringAttr(el, kAXRoleAttribute);

        char *sub = copyStringAttr(el, kAXSubroleAttribute);
        BOOL secure = sub && strcmp(sub, "AXSecureTextField") == 0;
        free(sub);
        if (secure) { CFRelease(el); out->err = -5; return; }

        // 1) 普通读法；2) 网页文字标记
        CFTypeRef v = copyAttr(el, kAXSelectedTextAttribute);
        CFStringRef s = copyAsString(v);
        if (v) CFRelease(v);
        NSString *text = s ? (__bridge_transfer NSString *)s : nil;
        CGRect markerRect = CGRectZero;
        int markerHasRect = 0;
        BOOL viaMarker = NO;
        if (text.length == 0) {
            text = selectedTextByMarker(el, &markerRect, &markerHasRect);
            viaMarker = text.length > 0;
        }
        if (text.length == 0) {
            CFRelease(el);
            out->err = -3;
            return;
        }
        out->text = strdup(text.UTF8String);

        pid_t pid = 0;
        AXUIElementGetPid(el, &pid);
        out->pid = (int)pid;
        NSRunningApplication *owner = [NSRunningApplication runningApplicationWithProcessIdentifier:pid];
        if (owner) {
            free(out->appName);
            free(out->bundleID);
            out->appName = nsToUTF8([owner localizedName]);
            out->bundleID = nsToUTF8([owner bundleIdentifier]);
        }

        if (out->role && (strcmp(out->role, "AXTextField") == 0 || strcmp(out->role, "AXTextArea") == 0 ||
                          strcmp(out->role, "AXComboBox") == 0 || strcmp(out->role, "AXSearchField") == 0)) {
            out->editable = 1;
        }

        // 选中范围的屏幕矩形；多行时一般是外接矩形
        if (viaMarker) {
            if (markerHasRect) {
                out->hasRect = 1;
                out->x = markerRect.origin.x; out->y = markerRect.origin.y;
                out->w = markerRect.size.width; out->h = markerRect.size.height;
            }
        } else if ((v = copyAttr(el, kAXSelectedTextRangeAttribute))) {
            CFRange r;
            if (CFGetTypeID(v) == AXValueGetTypeID() && AXValueGetValue((AXValueRef)v, kAXValueTypeCFRange, &r) && r.length > 0) {
                CGRect rect;
                if (boundsForRange(el, r.location, r.length, &rect)) {
                    out->hasRect = 1;
                    out->x = rect.origin.x; out->y = rect.origin.y;
                    out->w = rect.size.width; out->h = rect.size.height;
                }
            }
            CFRelease(v);
        }
        CFRelease(el);
    }
}

void ax_free_selection(AxSelection *out) {
    if (!out) return;
    free(out->text);     out->text = NULL;
    free(out->appName);  out->appName = NULL;
    free(out->bundleID); out->bundleID = NULL;
    free(out->role);     out->role = NULL;
}

static NSArray<NSPasteboardItem *> *snapshotPasteboard(NSPasteboard *pb) {
    NSMutableArray<NSPasteboardItem *> *saved = [NSMutableArray array];
    for (NSPasteboardItem *it in pb.pasteboardItems) {
        NSPasteboardItem *copy = [[NSPasteboardItem alloc] init];
        for (NSPasteboardType t in it.types) {
            NSData *d = [it dataForType:t];
            if (d) [copy setData:d forType:t];
        }
        [saved addObject:copy];
    }
    return saved;
}

static void postCmdKey(CGKeyCode key) {
    CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateCombinedSessionState);
    CGEventRef down = CGEventCreateKeyboardEvent(src, key, true);
    CGEventRef up = CGEventCreateKeyboardEvent(src, key, false);
    CGEventSetFlags(down, kCGEventFlagMaskCommand);
    CGEventSetFlags(up, kCGEventFlagMaskCommand);
    CGEventPost(kCGHIDEventTap, down);
    CGEventPost(kCGHIDEventTap, up);
    CFRelease(down);
    CFRelease(up);
    if (src) CFRelease(src);
}

// 在调用线程上同步做（会等最多 0.4s），不要在主线程调用。
char *ax_copy_selection(void) {
    @autoreleasepool {
        NSPasteboard *pb = NSPasteboard.generalPasteboard;
        NSArray<NSPasteboardItem *> *saved = snapshotPasteboard(pb);
        NSInteger before = pb.changeCount;
        postCmdKey((CGKeyCode)kVK_ANSI_C);
        NSString *got = nil;
        for (int i = 0; i < 20; i++) {
            usleep(20000);
            if (pb.changeCount != before) {
                got = [pb stringForType:NSPasteboardTypeString];
                break;
            }
        }
        if (pb.changeCount != before) {
            [pb clearContents];
            if (saved.count) [pb writeObjects:saved];
        }
        return got.length ? strdup(got.UTF8String) : NULL;
    }
}

void pasteboard_set(const char *text) {
    @autoreleasepool {
        NSString *t = [NSString stringWithUTF8String:text] ?: @"";
        NSPasteboard *pb = NSPasteboard.generalPasteboard;
        [pb clearContents];
        [pb setString:t forType:NSPasteboardTypeString];
    }
}

// ── 手动检查（⌃⌥R）：读不到输入框的 App（微信等）用键盘取、用粘贴换 ─────────────

static void postKey(CGKeyCode key, CGEventFlags flags) {
    CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateCombinedSessionState);
    CGEventRef down = CGEventCreateKeyboardEvent(src, key, true);
    CGEventRef up = CGEventCreateKeyboardEvent(src, key, false);
    CGEventSetFlags(down, flags);
    CGEventSetFlags(up, flags);
    CGEventPost(kCGHIDEventTap, down);
    CGEventPost(kCGHIDEventTap, up);
    CFRelease(down);
    CFRelease(up);
    if (src) CFRelease(src);
}

// ax_copy_all：⌘A ⌘C 取输入框全部内容，取完按 → 取消全选（免得接着打字把全文换掉），并恢复剪贴板。
// 在调用线程上同步做（最多等 0.4s），不要在主线程调用。
char *ax_copy_all(void) {
    @autoreleasepool {
        NSPasteboard *pb = NSPasteboard.generalPasteboard;
        NSArray<NSPasteboardItem *> *saved = snapshotPasteboard(pb);
        NSInteger before = pb.changeCount;
        postKey((CGKeyCode)kVK_ANSI_A, kCGEventFlagMaskCommand);
        usleep(30000);
        postKey((CGKeyCode)kVK_ANSI_C, kCGEventFlagMaskCommand);
        NSString *got = nil;
        for (int i = 0; i < 20; i++) {
            usleep(20000);
            if (pb.changeCount != before) {
                got = [pb stringForType:NSPasteboardTypeString];
                break;
            }
        }
        postKey((CGKeyCode)kVK_RightArrow, 0);
        if (pb.changeCount != before) {
            [pb clearContents];
            if (saved.count) [pb writeObjects:saved];
        }
        return got.length ? strdup(got.UTF8String) : NULL;
    }
}

// paste_replace_all：⌘A 后粘贴 text，替换输入框全部内容（剪贴板 0.5s 后恢复）。不要在主线程调用。
void paste_replace_all(const char *text) {
    @autoreleasepool {
        NSString *t = [NSString stringWithUTF8String:text] ?: @"";
        postKey((CGKeyCode)kVK_ANSI_A, kCGEventFlagMaskCommand);
        usleep(30000);
        if ([NSThread isMainThread]) pasteText(t);
        else dispatch_sync(dispatch_get_main_queue(), ^{ pasteText(t); });
    }
}

// ax_front_window_rect：前台 App 焦点窗口（或主窗口）的屏幕矩形（AX 坐标）。读不到返回 0。
int ax_front_window_rect(double *x, double *y, double *w, double *h) {
    @autoreleasepool {
        NSRunningApplication *front = [[NSWorkspace sharedWorkspace] frontmostApplication];
        if (!front || [front processIdentifier] == getpid()) return 0;
        AXUIElementRef app = AXUIElementCreateApplication([front processIdentifier]);
        if (!app) return 0;
        CFTypeRef win = copyAttr(app, kAXFocusedWindowAttribute);
        if (!isAXElement(win)) { if (win) CFRelease(win); win = copyAttr(app, kAXMainWindowAttribute); }
        CFRelease(app);
        if (!isAXElement(win)) { if (win) CFRelease(win); return 0; }
        int ok = 0;
        CFTypeRef pv = copyAttr((AXUIElementRef)win, kAXPositionAttribute);
        CFTypeRef sv = copyAttr((AXUIElementRef)win, kAXSizeAttribute);
        CGPoint p; CGSize s;
        if (pv && sv && AXValueGetValue((AXValueRef)pv, kAXValueTypeCGPoint, &p) && AXValueGetValue((AXValueRef)sv, kAXValueTypeCGSize, &s)) {
            *x = p.x; *y = p.y; *w = s.width; *h = s.height;
            ok = 1;
        }
        if (pv) CFRelease(pv);
        if (sv) CFRelease(sv);
        CFRelease(win);
        return ok;
    }
}

// ── 光标不可信时（飞书）：用最后一段文字的末尾当光标 ──────────────────
// 飞书的输入框是 AXTextArea > AXGroup（段落）> AXStaticText（文字片段），外层光标永远报 0，
// 但每段文字是带位置的子元素。按文档顺序找最后一个有实际文字的 AXStaticText，
// 查它最后一个字的矩形，把右边缘当作光标（TextWarden 对 Slack / Notion 也是逐个子文字元素查位置）。

static BOOL isRealChar(unichar c) {
    return c != 0x200b && c != 0xfeff && c != 0x2060 && ![[NSCharacterSet whitespaceAndNewlineCharacterSet] characterIsMember:c];
}

static void lastTextRun(AXUIElementRef el, int depth, int *budget, AXUIElementRef *best, NSInteger *bestIdx) {
    if (depth > 12 || *budget <= 0) return;
    (*budget)--;
    char *role = copyStringAttr(el, kAXRoleAttribute);
    BOOL isText = role && strcmp(role, "AXStaticText") == 0;
    free(role);
    if (isText) {
        CFTypeRef v = copyAttr(el, kAXValueAttribute);
        CFStringRef s = copyAsString(v);
        if (v) CFRelease(v);
        if (s) {
            NSString *str = (__bridge_transfer NSString *)s;
            for (NSInteger i = (NSInteger)str.length - 1; i >= 0; i--) {
                if (isRealChar([str characterAtIndex:i])) {
                    if (*best) CFRelease(*best);
                    *best = (AXUIElementRef)CFRetain(el); // 文档顺序里越靠后越新
                    *bestIdx = i;
                    break;
                }
            }
        }
        return;
    }
    CFTypeRef kids = copyAttr(el, kAXChildrenAttribute);
    if (kids && CFGetTypeID(kids) == CFArrayGetTypeID()) {
        for (id k in (__bridge NSArray *)kids) lastTextRun((__bridge AXUIElementRef)k, depth + 1, budget, best, bestIdx);
    }
    if (kids) CFRelease(kids);
}

int ax_text_end_rect(double *x, double *y, double *w, double *h) {
    @autoreleasepool {
        NSRunningApplication *front = [[NSWorkspace sharedWorkspace] frontmostApplication];
        if (!front || [front processIdentifier] == getpid()) return 0;
        AXUIElementRef el = copyFocusedElement([front processIdentifier]);
        if (!el) return 0;
        AXUIElementRef best = NULL;
        NSInteger idx = -1;
        int budget = 400;
        lastTextRun(el, 0, &budget, &best, &idx);
        CFRelease(el);
        if (!best) return 0;
        CGRect r;
        int ok = boundsForRange(best, idx, 1, &r);
        if (!ok) {
            // 子元素不支持按字查位置：退而用整段文字的矩形右下角
            CFTypeRef pv = copyAttr(best, kAXPositionAttribute), sv = copyAttr(best, kAXSizeAttribute);
            CGPoint p; CGSize s;
            if (pv && sv && AXValueGetValue((AXValueRef)pv, kAXValueTypeCGPoint, &p) && AXValueGetValue((AXValueRef)sv, kAXValueTypeCGSize, &s)) {
                r = CGRectMake(p.x + s.width - 1, p.y + s.height - MIN(s.height, 20), 1, MIN(s.height, 20));
                ok = 1;
            }
            if (pv) CFRelease(pv);
            if (sv) CFRelease(sv);
        }
        CFRelease(best);
        if (!ok) return 0;
        *x = r.origin.x + r.size.width; *y = r.origin.y; *w = 1; *h = r.size.height;
        return 1;
    }
}

void ax_enable_web_accessibility(int pid) {
    @autoreleasepool { enableManualAccessibility((pid_t)pid); }
}
