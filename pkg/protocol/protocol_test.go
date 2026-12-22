package protocol

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestNormalizeEnglishName(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"Benny", "benny", true},
		{"  kevin_01 ", "kevin_01", true},
		{"a1", "a1", true},
		{"a", "", false},
		{"1benny", "", false},
		{"benny wen", "", false},
		{"本伟", "", false},
		{"../benny", "", false},
		{strings.Repeat("a", 25), "", false},
	}
	for _, tc := range cases {
		got, err := NormalizeEnglishName(tc.in)
		if tc.ok {
			if err != nil {
				t.Errorf("NormalizeEnglishName(%q) 意外失败: %v", tc.in, err)
				continue
			}
			if got != tc.want {
				t.Errorf("NormalizeEnglishName(%q) = %q，期望 %q", tc.in, got, tc.want)
			}
			continue
		}
		if err == nil {
			t.Errorf("NormalizeEnglishName(%q) 期望失败，实际得到 %q", tc.in, got)
		} else if !errors.Is(err, ErrInvalidEnglishName) {
			t.Errorf("NormalizeEnglishName(%q) 错误类型不符: %v", tc.in, err)
		}
	}
}

func TestNormalizeMessage(t *testing.T) {
	got, err := NormalizeMessage("   ")
	if err != nil || got != DefaultRequestText {
		t.Fatalf("空消息应回退默认文案，得到 %q, err=%v", got, err)
	}
	got, err = NormalizeMessage("  帮我开下门  ")
	if err != nil || got != "帮我开下门" {
		t.Fatalf("普通消息去空白失败: %q, err=%v", got, err)
	}
	// 80 个中文字符按 rune 计数（字节数远超 80）。
	okMsg := strings.Repeat("门", MaxMessageRunes)
	if _, err := NormalizeMessage(okMsg); err != nil {
		t.Fatalf("80 个中文字符应允许: %v", err)
	}
	if _, err := NormalizeMessage(okMsg + "门"); !errors.Is(err, ErrMessageTooLong) {
		t.Fatalf("81 个字符应报 ErrMessageTooLong，得到 %v", err)
	}
}

func TestAvatarRules(t *testing.T) {
	base, err := NormalizeAvatarBase("")
	if err != nil || base != "/avatars/" {
		t.Fatalf("默认头像路径不符: %q, %v", base, err)
	}
	base, err = NormalizeAvatarBase("avatars")
	if err != nil || base != "/avatars/" {
		t.Fatalf("相对头像路径规范化失败: %q, %v", base, err)
	}
	if _, err := NormalizeAvatarBase("/avatars/../secret/"); err == nil {
		t.Fatal("包含 .. 的头像路径应被拒绝")
	}
	base, err = NormalizeAvatarBase("https://cdn.example.com/avatars")
	if err != nil || base != "https://cdn.example.com/avatars/" {
		t.Fatalf("绝对头像地址规范化失败: %q, %v", base, err)
	}
	if _, err := NormalizeAvatarBase("ftp://cdn.example.com/a/"); err == nil {
		t.Fatal("非 http/https 绝对地址应被拒绝")
	}

	ext, err := NormalizeAvatarExt("")
	if err != nil || ext != "png" {
		t.Fatalf("默认扩展名应为 png: %q, %v", ext, err)
	}
	ext, err = NormalizeAvatarExt(".JPG")
	if err != nil || ext != "jpg" {
		t.Fatalf("扩展名规范化失败: %q, %v", ext, err)
	}
	if _, err := NormalizeAvatarExt("p/ng"); err == nil {
		t.Fatal("非法扩展名应被拒绝")
	}

	if got := AvatarURL("/avatars/", "Benny", "png"); got != "/avatars/benny.png" {
		t.Errorf("相对头像 URL = %q", got)
	}
	if got := AvatarURL("https://cdn.example.com/avatars", "kevin", "jpg"); got != "https://cdn.example.com/avatars/kevin.jpg" {
		t.Errorf("绝对头像 URL = %q", got)
	}
}

func TestFrameRoundTripAndSnapshotJSON(t *testing.T) {
	raw, err := MarshalFrame(FrameClientState, ClientStateData{ScreenLocked: true, ManualStatus: ManualDND})
	if err != nil {
		t.Fatalf("MarshalFrame 失败: %v", err)
	}
	frame, err := ParseFrame(raw)
	if err != nil {
		t.Fatalf("ParseFrame 失败: %v", err)
	}
	if frame.Type != FrameClientState {
		t.Fatalf("帧类型 = %q", frame.Type)
	}
	var state ClientStateData
	if err := frame.DecodeData(&state); err != nil {
		t.Fatalf("DecodeData 失败: %v", err)
	}
	if !state.ScreenLocked || state.ManualStatus != ManualDND {
		t.Fatalf("载荷不符: %+v", state)
	}

	ping, err := MarshalFrame(FramePing, nil)
	if err != nil {
		t.Fatalf("MarshalFrame(ping) 失败: %v", err)
	}
	if strings.Contains(string(ping), `"data"`) {
		t.Fatalf("无载荷帧不应带 data: %s", ping)
	}

	snap := Snapshot{
		Me:                Member{ID: 1, EnglishName: "benny", AvatarURL: "/avatars/benny.png", Presence: PresenceAtDesk},
		Members:           []Member{{ID: 1, EnglishName: "benny", AvatarURL: "/avatars/benny.png", Presence: PresenceAtDesk}},
		ActiveRequests:    []Request{},
		RecentRequests:    []Request{},
		ServerTime:        1700000000,
		RequestTTLSeconds: 120,
	}
	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	if !strings.Contains(string(data), `"active_requests":[]`) || !strings.Contains(string(data), `"recent_requests":[]`) {
		t.Fatalf("空列表应序列化为 [] 而不是 null: %s", data)
	}
	if strings.Contains(string(data), "password") || strings.Contains(string(data), "token") {
		t.Fatalf("快照不应包含敏感字段: %s", data)
	}
}

func TestErrorEnvelopeJSON(t *testing.T) {
	data, err := json.Marshal(ErrorResponse{Error: ErrorBody{Code: CodeInvalidCredentials, Message: "口令不正确"}})
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]map[string]string
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed["error"]["code"] != CodeInvalidCredentials || parsed["error"]["message"] == "" {
		t.Fatalf("错误信封字段不符: %s", data)
	}
	if len(parsed["error"]) != 2 {
		t.Fatalf("错误信封应只有 code/message 两个必需字段: %s", data)
	}
}
