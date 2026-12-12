#ifndef AX_DARWIN_H
#define AX_DARWIN_H

// 所有偏移和长度都是 UTF-16 码元（与 CFString / AX 一致）。
typedef struct {
    char *appName;
    char *bundleID;
    int   pid;
    char *role;
    char *subrole;
    char *title;
    char *value;      // 读到的文本片段；长文本只取光标附近一段
    int   valueBase;  // value 在整段文本里的起始偏移
    int   valueLen;   // 整段文本总长度
    int   caretLoc;
    int   caretLen;
    int   hasRect;    // 输入框矩形（AX 坐标：主屏左上为原点，y 向下）
    double x, y, w, h;
    int   hasCaretRect; // 光标所在位置的矩形
    double cx, cy, cw, ch;
    int   secure;       // 密码框
    int   secureInput;  // 系统处于安全输入状态（任何 App 打开了密码输入）
    int   imeCJK;       // 当前输入法是中/日/韩
    int   editable;
    int   placeholder;  // 读到的值被判成占位提示，已清空
    char *rawValue;     // 判成占位前的原值（仅 placeholder=1 时有，诊断用）
    int   err;
} AxField;

int  ax_is_trusted(void);
void ax_request_trust(void); // 弹系统授权框（只在未授权时有效）
void ax_read_focused(AxField *out);
void ax_free_field(AxField *out);

// 把焦点输入框里 [loc, loc+len)（UTF-16）替换成 text。替换前核对那一段仍是 expect、焦点仍在 pid。
// 返回 0：AX 直接替换成功；1：已用剪贴板粘贴（之后自动恢复剪贴板）；
// -1：找不到输入框 / 焦点换了；-2：文字已被改动；-3：选不中那一段；-4：替换后状态不明，未再尝试。
int ax_replace(int pid, int loc, int len, const char *expect, const char *text);

// 划词：读前台 App 里选中的文字和它的屏幕矩形（AX 坐标）。读不到时 err != 0。
typedef struct {
    char *text;
    char *appName;
    char *bundleID;
    char *role;       // 焦点元素的角色（诊断用，读不到选区时也会填）
    int   pid;
    int   editable;   // 选中发生在可编辑的输入框里（多半是在改字，不弹划词）
    int   hasRect;
    double x, y, w, h;
    int   err;
} AxSelection;

void ax_read_selection(AxSelection *out);
void ax_free_selection(AxSelection *out);

// 读不到选中文字时的兜底：模拟 ⌘C 取剪贴板，取完恢复原剪贴板。返回值由调用方 free；没取到返回 NULL。
char *ax_copy_selection(void);

// 手动检查（⌃⌥R）：⌘A ⌘C 取输入框全部内容（取完取消全选、恢复剪贴板），调用方 free；没取到返回 NULL。不要在主线程调用。
char *ax_copy_all(void);
// ⌘A 后粘贴，替换输入框全部内容（剪贴板 0.5s 后恢复）。不要在主线程调用。
void paste_replace_all(const char *text);
// 前台 App 焦点窗口的屏幕矩形（AX 坐标），读不到返回 0。
int ax_front_window_rect(double *x, double *y, double *w, double *h);

// 把文字放进剪贴板（划词结果点击复制）。
void pasteboard_set(const char *text);

// 光标不可信的输入框（飞书）：最后一段实际文字末尾的矩形（AX 坐标），当作光标。读不到返回 0。
int ax_text_end_rect(double *x, double *y, double *w, double *h);

// 让 Electron 程序公开网页内容的无障碍信息（每个进程只设一次，别的 App 会忽略）。
void ax_enable_web_accessibility(int pid);

// 诊断：焦点输入框的全部属性（名字、是否可写、值），调用方 free。
char *ax_dump_focused(void);
// 诊断：App 的属性和焦点窗口往下几层的元素树，调用方 free。
char *ax_dump_app(int pid);

#endif
