# 变更状态

mode: standard
档位: M
形态: Windows 桌面客户端缺陷修复（锁屏状态解析 + 点名提醒控制台/窗口恢复）
技术栈: Go 1.25 + Wails v3 + Windows 系统调用（wtsapi32 / winmm / user32）
验收方式: 构建与 Go 测试 + Windows 交叉编译 + scripts/smoke-windows-fix.sh + Windows 实机人工清单
更新: 2026-12-25