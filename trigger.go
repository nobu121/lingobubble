package main

import (
	"strings"
	"time"
	"unicode/utf8"
)

// Trigger 决定什么时候把当前句送去模型：文字停下来一段时间才触发，同一句只触发一次。
type Trigger struct {
	Debounce          time.Duration // 普通停顿
	PunctDebounce     time.Duration // 句末刚打完标点，可以快一点
	ComposingDebounce time.Duration // 疑似拼音组字中，多等一会

	text      string
	changedAt time.Time
	composing bool
	fired     bool
	lastSent  string
}

func newTrigger() *Trigger {
	return &Trigger{
		Debounce:          600 * time.Millisecond,
		PunctDebounce:     150 * time.Millisecond,
		ComposingDebounce: 1500 * time.Millisecond,
	}
}

// Update 喂入最新一次采样。
func (t *Trigger) Update(now time.Time, sentence string, composing bool) {
	if sentence != t.text {
		t.text = sentence
		t.changedAt = now
		t.fired = false
	}
	t.composing = composing
}

// Ready 在满足等待条件时返回要发送的句子；同一句只返回一次，和上次发过的相同也不再发。
func (t *Trigger) Ready(now time.Time) (string, bool) {
	if t.fired || !hasWords(t.text) {
		return "", false
	}
	if now.Sub(t.changedAt) < t.wait() {
		return "", false
	}
	t.fired = true
	if t.text == t.lastSent {
		return "", false
	}
	t.lastSent = t.text
	return t.text, true
}

func (t *Trigger) wait() time.Duration {
	if t.composing {
		return t.ComposingDebounce
	}
	if r, _ := utf8.DecodeLastRuneInString(strings.TrimRight(t.text, " ")); isHardStop(r) || r == '.' {
		return t.PunctDebounce
	}
	return t.Debounce
}

// Reset 在换了输入框或输入框消失时调用。
func (t *Trigger) Reset() {
	*t = Trigger{Debounce: t.Debounce, PunctDebounce: t.PunctDebounce, ComposingDebounce: t.ComposingDebounce}
}
