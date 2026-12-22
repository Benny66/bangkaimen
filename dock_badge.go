package main

import "strconv"

// dockBadgeLabel 把当前提醒数量转成程序坞角标文案；0 表示清除角标。
// 超过 99 条时显示 99+，避免长数字把 Dock 角标撑得过宽。
func dockBadgeLabel(alertCount int) string {
	if alertCount <= 0 {
		return ""
	}
	if alertCount > 99 {
		return "99+"
	}
	return strconv.Itoa(alertCount)
}

// dockBadgeLabelWriter 是平台角标写入入口；单独抽出变量以便单测替换。
var dockBadgeLabelWriter = setDockBadgeLabel
