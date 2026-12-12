#ifndef INSPECTOR_DARWIN_H
#define INSPECTOR_DARWIN_H

// 开发版调试工具：元素检查器。第一次调用进入检查模式（红框 + 属性面板跟着鼠标），
// 第二次调用把当前元素写进 ~/Library/Logs/LingoBubble-inspect.txt 并退出。任意线程可调。
void inspector_toggle(void);

#endif
