// Package store 是服务端的 SQLite 持久化层：成员与求助单两张核心表。
//
// 在线状态不落库（只存在 Hub 内存）；本包只负责成员与求助单的增删改查及
// 带状态条件的原子迁移，业务规则（权限、路由、广播）在 hub 包实现。
package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"bangkaimeng/pkg/protocol"
)

// Member 是成员持久化模型；english_name 唯一。
type Member struct {
	ID          uint   `gorm:"primaryKey"`
	EnglishName string `gorm:"uniqueIndex;size:24;not null"`
	CreatedAt   int64  `gorm:"autoCreateTime"`
	UpdatedAt   int64  `gorm:"autoUpdateTime"`
}

// DoorRequest 是求助单持久化模型。
type DoorRequest struct {
	ID             uint   `gorm:"primaryKey"`
	RequesterID    uint   `gorm:"index;not null"`
	Scope          string `gorm:"size:16;not null"`
	TargetMemberID uint   `gorm:"index;not null;default:0"`
	Message        string `gorm:"size:255;not null"`
	Status         string `gorm:"index;size:16;not null"`
	AcceptedBy     uint   `gorm:"not null;default:0"`
	AcceptedAt     int64  `gorm:"not null;default:0"`
	OpenedBy       uint   `gorm:"not null;default:0"`
	OpenedAt       int64  `gorm:"not null;default:0"`
	CancelledAt    int64  `gorm:"not null;default:0"`
	ExpiredAt      int64  `gorm:"not null;default:0"`
	CreatedAt      int64  `gorm:"index;not null;default:0"`
	UpdatedAt      int64  `gorm:"not null;default:0"`
	ExpiresAt      int64  `gorm:"index;not null;default:0"`
}

// Store 封装数据库连接与查询。
type Store struct {
	db *gorm.DB
}

// Open 打开（并在需要时创建）SQLite 数据库，执行 AutoMigrate。
func Open(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("数据库路径不能为空")
	}
	if !isMemoryDSN(path) {
		dir := filepath.Dir(path)
		if dir != "." && dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("创建数据库目录失败: %w", err)
			}
		}
	}
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{
		NowFunc: func() time.Time { return time.Now().Local() },
		// 记录不存在是正常业务分支（如首次登录），不应刷屏；真正的错误由调用方处理并记录。
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return nil, fmt.Errorf("打开数据库失败: %w", err)
	}
	if err := db.AutoMigrate(&Member{}, &DoorRequest{}); err != nil {
		if sqlDB, e := db.DB(); e == nil {
			_ = sqlDB.Close()
		}
		return nil, fmt.Errorf("迁移数据库失败: %w", err)
	}
	return &Store{db: db}, nil
}

func isMemoryDSN(path string) bool {
	return path == ":memory:" || strings.HasPrefix(path, "file::memory:")
}

// DB 暴露底层连接（供测试与诊断使用；业务包不得绕过 Store 直接查询）。
func (s *Store) DB() *gorm.DB {
	return s.db
}

// Close 关闭数据库连接。
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	sqlDB, err := s.db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

// FindOrCreateMember 按已规范化的英文名查找成员，不存在则创建。
func (s *Store) FindOrCreateMember(englishName string) (Member, bool, error) {
	var m Member
	err := s.db.Where("english_name = ?", englishName).First(&m).Error
	if err == nil {
		return m, false, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return Member{}, false, err
	}

	created := Member{EnglishName: englishName}
	if err := s.db.Create(&created).Error; err != nil {
		// 并发首次登录可能撞唯一索引：回查一次即可。
		var existing Member
		if e := s.db.Where("english_name = ?", englishName).First(&existing).Error; e == nil {
			return existing, false, nil
		}
		return Member{}, false, err
	}
	return created, true, nil
}

// IsNotFound 报告错误是否为记录不存在（避免调用方直接依赖 gorm）。
func IsNotFound(err error) bool {
	return errors.Is(err, gorm.ErrRecordNotFound)
}

// GetMember 按 ID 查成员。
func (s *Store) GetMember(id uint) (Member, error) {
	var m Member
	if err := s.db.First(&m, id).Error; err != nil {
		return Member{}, err
	}
	return m, nil
}

// ListMembers 按英文名升序返回全部成员。
func (s *Store) ListMembers() ([]Member, error) {
	var members []Member
	if err := s.db.Order("english_name ASC").Find(&members).Error; err != nil {
		return nil, err
	}
	return members, nil
}

// CreateRequest 写入一条求助单，并回填自增 ID。
func (s *Store) CreateRequest(req *DoorRequest) error {
	if req == nil {
		return errors.New("求助单不能为空")
	}
	return s.db.Create(req).Error
}

// GetRequest 按 ID 查求助单。
func (s *Store) GetRequest(id uint) (DoorRequest, error) {
	var req DoorRequest
	if err := s.db.First(&req, id).Error; err != nil {
		return DoorRequest{}, err
	}
	return req, nil
}

// ActiveRequestByRequester 查找某成员当前进行中的求助（pending/accepted 且未过期）。
func (s *Store) ActiveRequestByRequester(requesterID uint, now int64) (DoorRequest, bool, error) {
	var req DoorRequest
	err := s.db.Where(
		"requester_id = ? AND status IN ? AND expires_at > ?",
		requesterID,
		[]string{string(protocol.RequestPending), string(protocol.RequestAccepted)},
		now,
	).Order("id DESC").First(&req).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return DoorRequest{}, false, nil
	}
	if err != nil {
		return DoorRequest{}, false, err
	}
	return req, true, nil
}

// ListActiveRequests 返回全部未结束且未过期的求助，按创建时间倒序。
func (s *Store) ListActiveRequests(now int64) ([]DoorRequest, error) {
	var reqs []DoorRequest
	err := s.db.Where(
		"status IN ? AND expires_at > ?",
		[]string{string(protocol.RequestPending), string(protocol.RequestAccepted)},
		now,
	).Order("created_at DESC, id DESC").Find(&reqs).Error
	if err != nil {
		return nil, err
	}
	return reqs, nil
}

// ListRecentRequests 返回最近 limit 条已结束求助，按创建时间倒序。
func (s *Store) ListRecentRequests(limit int) ([]DoorRequest, error) {
	if limit <= 0 {
		limit = protocol.HistoryLimit
	}
	var reqs []DoorRequest
	err := s.db.Where(
		"status IN ?",
		[]string{
			string(protocol.RequestOpened),
			string(protocol.RequestCancelled),
			string(protocol.RequestExpired),
		},
	).Order("created_at DESC, id DESC").Limit(limit).Find(&reqs).Error
	if err != nil {
		return nil, err
	}
	return reqs, nil
}

// ExpireDue 把到期的 pending/accepted 求助单置为 expired，返回本次真正变更的行。
func (s *Store) ExpireDue(now int64) ([]DoorRequest, error) {
	var due []DoorRequest
	if err := s.db.Where(
		"status IN ? AND expires_at <= ?",
		[]string{string(protocol.RequestPending), string(protocol.RequestAccepted)},
		now,
	).Order("id ASC").Find(&due).Error; err != nil {
		return nil, err
	}
	if len(due) == 0 {
		return []DoorRequest{}, nil
	}

	updated := make([]DoorRequest, 0, len(due))
	err := s.db.Transaction(func(tx *gorm.DB) error {
		for _, row := range due {
			res := tx.Model(&DoorRequest{}).
				Where("id = ? AND status IN ?", row.ID,
					[]string{string(protocol.RequestPending), string(protocol.RequestAccepted)}).
				Updates(map[string]any{
					"status":     string(protocol.RequestExpired),
					"expired_at": now,
					"updated_at": now,
				})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 1 {
				row.Status = string(protocol.RequestExpired)
				row.ExpiredAt = now
				row.UpdatedAt = now
				updated = append(updated, row)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// TransitionRequest 在状态属于 fromStatuses 时原子更新并返回更新后的完整行；
// 条件不满足时 changed=false（调用方据此返回幂等结果或冲突错误）。
func (s *Store) TransitionRequest(id uint, fromStatuses []string, updates map[string]any, now int64) (DoorRequest, bool, error) {
	if len(fromStatuses) == 0 {
		return DoorRequest{}, false, errors.New("缺少前置状态")
	}
	clean := make(map[string]any, len(updates)+1)
	for k, v := range updates {
		clean[k] = v
	}
	clean["updated_at"] = now

	res := s.db.Model(&DoorRequest{}).
		Where("id = ? AND status IN ?", id, fromStatuses).
		Updates(clean)
	if res.Error != nil {
		return DoorRequest{}, false, res.Error
	}
	if res.RowsAffected == 0 {
		return DoorRequest{}, false, nil
	}
	row, err := s.GetRequest(id)
	if err != nil {
		return DoorRequest{}, false, err
	}
	return row, true, nil
}

// CleanupBefore 删除 created_at 早于 cutoff 的终态求助记录。
func (s *Store) CleanupBefore(cutoff int64) (int64, error) {
	res := s.db.Where(
		"status IN ? AND created_at < ?",
		[]string{
			string(protocol.RequestOpened),
			string(protocol.RequestCancelled),
			string(protocol.RequestExpired),
		},
		cutoff,
	).Delete(&DoorRequest{})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}
