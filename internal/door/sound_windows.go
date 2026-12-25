//go:build windows

package door

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

// winmm.dll 的 PlaySoundW 标志（winmm.h）。
const (
	sndAsync     = 0x0001     // 异步播放，立即返回
	sndNoDefault = 0x0002     // 找不到文件时不播放系统默认提示音
	sndFilename  = 0x00020000 // pszSound 是文件路径
)

var (
	modWinmm      = syscall.NewLazyDLL("winmm.dll")
	procPlaySound = modWinmm.NewProc("PlaySoundW")
)

// playSystemSound 在 Windows 上通过 winmm.dll 的 PlaySoundW 异步播放提示音。
//
// 为什么不用外部命令：客户端以 -H windowsgui 构建、没有控制台，启动控制台子系统
// 的子进程会让 Windows 为它新建一个可见的黑色控制台窗口，并在每次响铃时反复
// 弹出。PlaySoundW 是进程内系统调用，无子进程、无窗口。
func playSystemSound(path string) error {
	sound, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return fmt.Errorf("提示音路径无效: %w", err)
	}
	flags := uintptr(sndFilename | sndAsync | sndNoDefault)
	r1, _, lastErr := procPlaySound.Call(uintptr(unsafe.Pointer(sound)), 0, flags)
	// SND_ASYNC 立即返回；KeepAlive 确保路径指针在系统调用期间不被回收。
	runtime.KeepAlive(sound)
	if r1 == 0 {
		if lastErr == nil || lastErr == syscall.Errno(0) {
			lastErr = errors.New("PlaySoundW 返回失败")
		}
		return fmt.Errorf("启动提示音播放失败: %w", lastErr)
	}
	return nil
}
