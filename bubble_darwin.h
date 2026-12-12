#ifndef BUBBLE_DARWIN_H
#define BUBBLE_DARWIN_H

// 气泡与菜单栏图标。除 app_run 外都可以在任意线程调用，内部切到主线程执行。
// 坐标一律是 AX 全局坐标：主屏左上为原点，y 向下，单位是点。

// 透明面板的最大尺寸；可见的只是里面的白色胶囊（1 条译文 + 最多 3 条纠错）
#define BUBBLE_W 560
#define BUBBLE_H 220

enum { BUBBLE_DOT_IDLE = 0, BUBBLE_DOT_WAIT = 1, BUBBLE_DOT_READY = 2, BUBBLE_DOT_PRAISE = 3 };

typedef struct {
    double x, y, w, h;
} ScreenRect;

void app_init(void);               // 主线程：建 NSApplication、气泡、菜单栏图标
void app_run(void);                // 主线程：进入事件循环，不返回
void app_set_warning(const char *tip); // 菜单栏提示（NULL 清除），比如缺权限或缺 Key
// 菜单里「在 X 里启用」那一项（name=NULL 隐藏），同时更新菜单栏图标的状态灯（readable：读得到输入框）
void app_set_current_app(const char *name, int enabled, int readable);
void app_set_target_label(const char *label);            // 菜单里「目标语：X」
void app_set_targets(const char *labels, int current);   // 目标语子菜单：labels 换行分隔
void app_set_profiles(const char *spec, int curP, int curM); // 模型 ▸ 供应商 ▸ 模型：每行「供应商\t模型…」
void app_set_dev_menu(int on, const char *key, unsigned mods); // 开发版的「调试」一组（检查器快捷键只做显示）
void bubble_set_opacity(double v);                       // 0.3–1，同时更新菜单勾选

// text：主胶囊（译文或状态，dim=1 灰色）；issues：每行一条纠错，字段用 \t 分隔：原文 建议 原因
// hint：主胶囊右侧的灰色小字（如「⇥ 采用」），空串不显示
// loading=1：主胶囊显示三个跳动的点（等模型返回），忽略 text
void bubble_set(const char *text, const char *issues, const char *hint, int dot, int dim, int loading);
// 全局快捷键：id 1–15，按下时回调 goHotKey(id)。keycode 是 kVK_*，mods 是 Carbon 修饰键。返回 0 成功。
int  hotkey_register(int id, unsigned keycode, unsigned mods);
void hotkey_unregister(int id);
// 菜单里显示的快捷键（只是显示）；char 为空表示不显示
void app_set_menu_shortcuts(const char *toggleChar, unsigned toggleMods, const char *cycleChar, unsigned cycleMods);
// above：气泡在输入框上方（胶囊贴面板底部）还是下方（贴顶部）
void bubble_move(int x, int y, int above);
void bubble_show(void);
void bubble_hide(void);

int  screens_work_areas(ScreenRect *out, int max); // 返回屏幕数
int  status_item_rect(double *x, double *y, double *w, double *h); // 菜单栏图标矩形（AX 坐标）

// 菜单、设置
void app_set_selection_on(int on);                       // 菜单「划词翻译」的勾
void app_set_reset_visible(int on);                      // 「恢复气泡默认位置」是否显示
void app_set_usage(const char *today, const char *month); // 菜单里的用量两行
void app_open_guide(void); // 打开随 App 带的配置说明
void app_set_update_item(const char *title, int enabled, const char *tip); // 「检查更新…」菜单项
void bubble_set_wrap(int lines);                          // 主胶囊最多几行（划词翻译时放开）
void mouse_location(double *x, double *y);               // 鼠标位置（AX 坐标）

void open_accessibility_settings(void);

#endif
