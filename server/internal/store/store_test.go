package store

import (
	"errors"
	"path/filepath"
	"testing"

	"gorm.io/gorm"

	"bangkaimeng/pkg/protocol"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestFindOrCreateMemberAndList(t *testing.T) {
	st := openTestStore(t)

	m1, created, err := st.FindOrCreateMember("benny")
	if err != nil {
		t.Fatal(err)
	}
	if !created || m1.ID == 0 || m1.EnglishName != "benny" {
		t.Fatalf("首次创建结果不符: %+v created=%v", m1, created)
	}
	m2, created, err := st.FindOrCreateMember("benny")
	if err != nil {
		t.Fatal(err)
	}
	if created || m2.ID != m1.ID {
		t.Fatalf("再次查找应复用同一成员: %+v created=%v", m2, created)
	}
	if _, _, err := st.FindOrCreateMember("kevin"); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetMember(m1.ID)
	if err != nil || got.EnglishName != "benny" {
		t.Fatalf("GetMember 失败: %+v, %v", got, err)
	}
	if _, err := st.GetMember(9999); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("未知成员应返回 ErrRecordNotFound，得到 %v", err)
	}
	members, err := st.ListMembers()
	if err != nil {
		t.Fatal(err)
	}
	if len(members) != 2 || members[0].EnglishName != "benny" || members[1].EnglishName != "kevin" {
		t.Fatalf("成员应按英文名升序: %+v", members)
	}
}

func TestRequestQueriesAndTransitions(t *testing.T) {
	st := openTestStore(t)
	now := int64(1_700_000_000)

	r1 := &DoorRequest{
		RequesterID: 1, Scope: string(protocol.ScopeAll), Message: "帮我开门",
		Status: string(protocol.RequestPending), CreatedAt: now, UpdatedAt: now, ExpiresAt: now + 120,
	}
	if err := st.CreateRequest(r1); err != nil {
		t.Fatal(err)
	}
	if r1.ID == 0 {
		t.Fatal("CreateRequest 应回填 ID")
	}
	got, err := st.GetRequest(r1.ID)
	if err != nil || got.RequesterID != 1 || got.Status != string(protocol.RequestPending) {
		t.Fatalf("GetRequest 结果不符: %+v, %v", got, err)
	}

	active, ok, err := st.ActiveRequestByRequester(1, now+10)
	if err != nil || !ok || active.ID != r1.ID {
		t.Fatalf("应查到活动求助: %+v ok=%v err=%v", active, ok, err)
	}
	if _, ok, err := st.ActiveRequestByRequester(1, now+121); err != nil || ok {
		t.Fatalf("过期后不应再算活动求助: ok=%v err=%v", ok, err)
	}

	// 条件迁移：只有 pending 能转 accepted，第二次应 changed=false。
	row, changed, err := st.TransitionRequest(r1.ID, []string{string(protocol.RequestPending)}, map[string]any{
		"status": string(protocol.RequestAccepted), "accepted_by": 2, "accepted_at": now + 5,
	}, now+5)
	if err != nil || !changed || row.Status != string(protocol.RequestAccepted) || row.AcceptedBy != 2 {
		t.Fatalf("首次迁移失败: %+v changed=%v err=%v", row, changed, err)
	}
	if _, changed, err := st.TransitionRequest(r1.ID, []string{string(protocol.RequestPending)}, map[string]any{
		"status": string(protocol.RequestAccepted),
	}, now+6); err != nil || changed {
		t.Fatalf("非 pending 条件迁移应 changed=false: changed=%v err=%v", changed, err)
	}

	list, err := st.ListActiveRequests(now + 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("活动求助列表不符: %+v, %v", list, err)
	}
	recent, err := st.ListRecentRequests(20)
	if err != nil || len(recent) != 0 {
		t.Fatalf("尚无终态记录: %+v, %v", recent, err)
	}

	// 到期迁移。
	due, err := st.ExpireDue(now + 120)
	if err != nil || len(due) != 1 || due[0].ID != r1.ID || due[0].Status != string(protocol.RequestExpired) || due[0].ExpiredAt != now+120 {
		t.Fatalf("ExpireDue 结果不符: %+v, %v", due, err)
	}
	if due2, err := st.ExpireDue(now + 120); err != nil || len(due2) != 0 {
		t.Fatalf("二次过期应为空: %+v, %v", due2, err)
	}

	recent, err = st.ListRecentRequests(20)
	if err != nil || len(recent) != 1 || recent[0].Status != string(protocol.RequestExpired) {
		t.Fatalf("终态记录不符: %+v, %v", recent, err)
	}
}

func TestListRecentLimitAndCleanup(t *testing.T) {
	st := openTestStore(t)
	now := int64(1_700_000_000)

	// 25 条终态 + 2 条活动，验证最近 20 条截断与清理只删旧终态。
	for i := 0; i < 25; i++ {
		status := string(protocol.RequestOpened)
		if i%3 == 0 {
			status = string(protocol.RequestCancelled)
		}
		req := &DoorRequest{
			RequesterID: uint(i + 1), Scope: string(protocol.ScopeAll), Message: "m",
			Status: status, CreatedAt: now - 1000 + int64(i*10), UpdatedAt: now, ExpiresAt: now + 120,
		}
		if err := st.CreateRequest(req); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		req := &DoorRequest{
			RequesterID: uint(100 + i), Scope: string(protocol.ScopeAll), Message: "active",
			Status: string(protocol.RequestPending), CreatedAt: now - 50, UpdatedAt: now, ExpiresAt: now + 120,
		}
		if err := st.CreateRequest(req); err != nil {
			t.Fatal(err)
		}
	}

	recent, err := st.ListRecentRequests(20)
	if err != nil {
		t.Fatal(err)
	}
	if len(recent) != 20 {
		t.Fatalf("应截断为 20 条，得到 %d", len(recent))
	}
	for i := 1; i < len(recent); i++ {
		if recent[i].CreatedAt > recent[i-1].CreatedAt {
			t.Fatalf("按创建时间倒序失败: %+v", recent)
		}
	}

	// 删除 created_at < now-900 的旧终态（共 10 条：i=0..9，created_at=now-1000..now-910），
	// 活动求助即使旧也不得受影响。
	deleted, err := st.CleanupBefore(now - 900)
	if err != nil || deleted != 10 {
		t.Fatalf("清理数量不符: %d, err=%v", deleted, err)
	}
	active, err := st.ListActiveRequests(now)
	if err != nil || len(active) != 2 {
		t.Fatalf("活动求助不应被清理: %+v, %v", active, err)
	}
}

func TestExpireAndTransitionKeepTimeFields(t *testing.T) {
	st := openTestStore(t)
	now := int64(1_700_000_000)
	req := &DoorRequest{
		RequesterID: 1, Scope: string(protocol.ScopeMember), TargetMemberID: 2, Message: "m",
		Status: string(protocol.RequestPending), CreatedAt: now, UpdatedAt: now, ExpiresAt: now + 30,
	}
	if err := st.CreateRequest(req); err != nil {
		t.Fatal(err)
	}
	// 到点边界：expires_at <= now 就算过期。
	due, err := st.ExpireDue(now + 30)
	if err != nil || len(due) != 1 || due[0].ID != req.ID {
		t.Fatalf("边界过期失败: %+v, %v", due, err)
	}
}
