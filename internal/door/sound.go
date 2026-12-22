package door

import (
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
)

//go:embed assets/alert.wav
var alertWAV []byte

// SoundPlayer 抽象提示音播放，便于测试替换。Play 应立即返回（不阻塞调用方）。
type SoundPlayer interface {
	Play() error
}

// SystemNotifier 抽象系统通知，生产实现复用 Wails notifications 服务。
type SystemNotifier interface {
	Notify(title, body string) error
}

// NewSystemLockDetector 返回当前平台的锁屏检测器。
func NewSystemLockDetector() LockDetector { return newPlatformLockDetector() }

// LockDetectionSupported 报告当前平台是否实现了锁屏检测。
func LockDetectionSupported() bool { return lockDetectionSupported() }

// systemSoundPlayer 将内嵌 WAV 落盘到临时文件，再调用平台播放器异步播放。
type systemSoundPlayer struct {
	once sync.Once
	path string
	err  error
}

// NewSystemSoundPlayer 创建默认提示音播放器。
func NewSystemSoundPlayer() SoundPlayer { return &systemSoundPlayer{} }

func (p *systemSoundPlayer) prepare() error {
	p.once.Do(func() {
		dir, err := os.MkdirTemp("", "bangkaimen-sound-")
		if err != nil {
			p.err = err
			return
		}
		path := filepath.Join(dir, "alert.wav")
		if err := os.WriteFile(path, alertWAV, 0o600); err != nil {
			p.err = err
			return
		}
		p.path = path
	})
	return p.err
}

func (p *systemSoundPlayer) Play() error {
	if err := p.prepare(); err != nil {
		return fmt.Errorf("准备提示音失败: %w", err)
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("afplay", p.path)
	case "windows":
		script := fmt.Sprintf("(New-Object Media.SoundPlayer '%s').PlaySync()", p.path)
		cmd = exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script)
	default:
		if _, err := exec.LookPath("paplay"); err == nil {
			cmd = exec.Command("paplay", p.path)
		} else if _, err := exec.LookPath("aplay"); err == nil {
			cmd = exec.Command("aplay", "-q", p.path)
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
