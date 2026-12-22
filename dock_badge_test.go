package main

import (
	"reflect"
	"testing"

	"bangkaimeng/internal/door"
)

func TestDockBadgeLabel(t *testing.T) {
	cases := []struct {
		count int
		want  string
	}{
		{-1, ""},
		{0, ""},
		{1, "1"},
		{2, "2"},
		{99, "99"},
		{100, "99+"},
	}
	for _, tc := range cases {
		if got := dockBadgeLabel(tc.count); got != tc.want {
			t.Errorf("dockBadgeLabel(%d) = %q, want %q", tc.count, got, tc.want)
		}
	}
}

func TestSyncDockBadgeOnlyWritesOnChange(t *testing.T) {
	oldWriter := dockBadgeLabelWriter
	defer func() { dockBadgeLabelWriter = oldWriter }()

	var calls []string
	dockBadgeLabelWriter = func(label string) {
		calls = append(calls, label)
	}

	a := &App{}
	a.syncDockBadge(nil)                   // 初始就是空角标，不写
	a.syncDockBadge(make([]door.Alert, 2)) // 2 → 写 "2"
	a.syncDockBadge(make([]door.Alert, 2)) // 未变化 → 不重复写
	a.syncDockBadge(make([]door.Alert, 1)) // 1 → 写 "1"
	a.syncDockBadge(nil)                   // 无提醒 → 清空
	if want := []string{"2", "1", ""}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("角标写入序列 = %v, want %v", calls, want)
	}
}
