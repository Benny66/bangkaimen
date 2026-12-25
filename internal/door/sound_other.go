//go:build !windows

package door

import (
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"runtime"
)

// playSystemSound 在 macOS/Linux 上异步启动系统播放器播放落盘后的 WAV 文件。
func playSystemSound(path string) error {
	var cmd *exec.Cmd
	if runtime.GOOS == "darwin" {
		cmd = exec.Command("afplay", path)
	} else {
		if _, err := exec.LookPath("paplay"); err == nil {
			cmd = exec.Command("paplay", path)
		} else if _, err := exec.LookPath("aplay"); err == nil {
			cmd = exec.Command("aplay", "-q", path)
		} else {
			return errors.New("当前平台缺少可用的音频播放器（paplay/aplay）")
		}
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动提示音播放失败: %w", err)
	}
	go func() {
		if err := cmd.Wait(); err != nil {
			slog.Warn("提示音播放结束异常", "err", err)
		}
	}()
	return nil
}
