package main

// Field 是一次采样得到的焦点输入框快照。偏移和长度都是 UTF-16 码元。
type Field struct {
	App      string
	BundleID string
	Pid      int
	Role     string
	Subrole  string
	Title    string

	Value     string // 光标附近的文本片段（短文本即全文）
	ValueBase int    // Value 在整段文本中的起始偏移
	ValueLen  int    // 整段文本总长度
	CaretLoc  int    // 相对整段文本
	CaretLen  int

	HasRect      bool
	Box          Rect // 输入框矩形
	HasCaretRect bool
	Caret        Rect // 光标矩形

	Secure      bool
	SecureInput bool
	IMECJK      bool
	Editable    bool
	Placeholder bool   // 读到的值被判成占位提示、已清空
	Err         int    // 读不到时的原因：-1 读不到焦点元素（App 没公开无障碍信息）
	Compose     bool   // 这是语泡自己的输入框（读不到的 App 里 ⌃⌥R 打开的），采用时直接改它
	RawValue    string // 判成占位前的原值（诊断用）
}

// CaretInValue 返回光标在 Value 内的偏移（UTF-16）。
func (f Field) CaretInValue() int {
	return f.CaretLoc - f.ValueBase
}

// Selection 是一次划词读到的内容。
type Selection struct {
	Role     string // 焦点元素角色（诊断用）
	Err      int    // 读不到时的错误码：-1 没焦点元素 / -3 没有选中文字 / -5 密码或安全输入
	Text     string
	App      string
	BundleID string
	Pid      int
	Editable bool
	HasRect  bool
	Rect     Rect
}
