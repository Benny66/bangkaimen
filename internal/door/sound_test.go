package door

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestEmbeddedAlertSoundAndPrepare(t *testing.T) {
	if len(alertWAV) < 1000 {
		t.Fatalf("内嵌提示音过小: %d 字节", len(alertWAV))
	}
	if string(alertWAV[:4]) != "RIFF" || string(alertWAV[8:12]) != "WAVE" {
		t.Fatalf("内嵌提示音不是合法 WAV 头: % x", alertWAV[:12])
	}
	player, ok := NewSystemSoundPlayer().(*systemSoundPlayer)
	if !ok {
		t.Fatal("NewSystemSoundPlayer 应返回 *systemSoundPlayer")
	}
	if err := player.prepare(); err != nil {
		t.Fatalf("prepare 失败: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Dir(player.path)) })
	got, err := os.ReadFile(player.path)
	if err != nil {
		t.Fatalf("读取落盘提示音失败: %v", err)
	}
	if !bytes.Equal(got, alertWAV) {
		t.Fatalf("落盘提示音内容与内嵌资源不一致: %d vs %d 字节", len(got), len(alertWAV))
	}
	if filepath.Base(player.path) != "alert.wav" {
		t.Errorf("提示音文件名不符: %s", player.path)
	}
	if err := player.prepare(); err != nil {
		t.Fatalf("重复 prepare 应复用已落盘文件: %v", err)
	}
}
