#ifndef COMPOSE_DARWIN_H
#define COMPOSE_DARWIN_H

// 语泡输入框：读不到输入框的 App（微信等）里，让用户在我们自己的输入框里写，写完再填回去。
// 面板不激活本 App（目标 App 始终在前台），但能成为 key window 接收键盘和输入法。
// 坐标一律是 AX 全局坐标（主屏左上为原点）。除查询函数外都可在任意线程调用。

// 打开输入框：anchorX/anchorY 是要贴近的位置，text 是预填内容；
// title 是顶栏标题（「写给 X」），pid 用来取图标，targetLabel 是目标语（「→ 英语」）。
void compose_open(double anchorX, double anchorY, const char *text, const char *appName, int pid, const char *targetLabel);
void compose_close(void);
void compose_set_title(const char *title, int warn); // 改顶栏标题；warn = 1 时橙色
int  compose_is_open(void);

// 把 [loc, loc+len)（UTF-16）从 expect 换成 text（采用建议），核对不上返回 0。
int  compose_replace(int loc, int len, const char *expect, const char *text);

// 当前内容、光标（UTF-16）、输入框矩形、光标矩形。调用方 free 返回的字符串。
char *compose_snapshot(int *caret, double *bx, double *by, double *bw, double *bh,
                       double *cx, double *cy, double *cw, double *ch);

// 粘贴文字到当前前台 App（不先全选）。不要在主线程调用。
void paste_only(const char *text);

#endif
