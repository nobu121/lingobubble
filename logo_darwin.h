#ifndef LOGO_DARWIN_H
#define LOGO_DARWIN_H
#import <Cocoa/Cocoa.h>

// 语泡的 logo（设计稿 D6「白胶囊 · 绿点」）：白色胶囊，左边一颗绿点，右边两行字——就是语泡气泡本身。
// 用在 App 图标和菜单栏；气泡里 16pt 太小，用简化版「带光环的绿点」（同时是状态灯，见 bubble_darwin.m）。
// 设计稿：docs/logo/logo-D-colors.html、docs/logo/logo-D6-simplified.html。矢量绘制，任何尺寸都清楚。

// 在 rect 里画 logo（按 64×64 的网格缩放，y 朝上）。templ=YES 时画单色模板（菜单栏用，点和字镂空）。
void lb_draw_logo(NSRect rect, BOOL templ);

// 菜单栏图标：按胶囊比例画成横图（胶囊高 13pt），单色模板。
NSImage *lb_menubar_image(void);

// 菜单栏图标带状态灯：state 0 镂空（没启用，就是模板图）/ 1 绿（已启用）/ 2 橙（已启用但读不到输入框）。
NSImage *lb_menubar_state_image(int state);

// App 图标：白色圆角方底 + 居中的 logo（按 1024 网格，macOS 图标规范）。
NSImage *lb_app_icon_image(CGFloat size);

#endif
