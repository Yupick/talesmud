package service

import (
	"errors"
	"strings"

	"github.com/talesmud/talesmud/pkg/entities/dungeons"
	r "github.com/talesmud/talesmud/pkg/repository"
)

// DungeonRuntimeError is a stable error contract shared by the game runtime
// and the HTTP bridge. Code is the intended HTTP status (404 missing, 409
// limit reached, 400 invalid definition/grid, 500 internal).
type DungeonRuntimeError struct {
	Code    int
	Message string
}

func (e *DungeonRuntimeError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// NewDungeonRuntimeError builds a stable runtime error.
func NewDungeonRuntimeError(code int, message string) error {
	return &DungeonRuntimeError{Code: code, Message: message}
}

// DungeonInstancesService provides logical functions over persisted live
// dungeon instances.
type DungeonInstancesService interface {
	List() ([]*dungeons.DungeonInstance, error)
	FindByID(id string) (*dungeons.DungeonInstance, error)
	Active() ([]*dungeons.DungeonInstance, error)
	FindByDungeonID(dungeonID string) ([]*dungeons.DungeonInstance, error)
	Create(inst *dungeons.DungeonInstance) (*dungeons.DungeonInstance, error)
	Update(inst *dungeons.DungeonInstance) error
	Delete(id string) error
}

type dungeonInstancesService struct {
	repo r.DungeonInstancesRepository
}

// NewDungeonInstancesService creates a new dungeon instances service.
func NewDungeonInstancesService(repo r.DungeonInstancesRepository) DungeonInstancesService {
	return &dungeonInstancesService{repo: repo}
}

func (s *dungeonInstancesService) List() ([]*dungeons.DungeonInstance, error) {
	return s.repo.FindAll()
}

func (s *dungeonInstancesService) FindByID(id string) (*dungeons.DungeonInstance, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, errors.New("dungeon instance id is required")
	}
	return s.repo.FindByID(id)
}

func (s *dungeonInstancesService) Active() ([]*dungeons.DungeonInstance, error) {
	return s.repo.FindActive()
}

func (s *dungeonInstancesService) FindByDungeonID(dungeonID string) ([]*dungeons.DungeonInstance, error) {
	dungeonID = strings.TrimSpace(dungeonID)
	if dungeonID == "" {
		return nil, errors.New("dungeon id is required")
	}
	return s.repo.FindByDungeonID(dungeonID)
}

func (s *dungeonInstancesService) Create(inst *dungeons.DungeonInstance) (*dungeons.DungeonInstance, error) {
	if inst == nil {
		return nil, errors.New("dungeon instance is required")
	}
	if strings.TrimSpace(inst.DungeonID) == "" {
		return nil, errors.New("dungeon id is required")
	}
	if strings.TrimSpace(inst.EntryRoomID) == "" {
		return nil, errors.New("entry room is required")
	}
	return s.repo.Create(inst)
}

func (s *dungeonInstancesService) Update(inst *dungeons.DungeonInstance) error {
	if inst == nil || inst.Entity == nil || strings.TrimSpace(inst.ID) == "" {
		return errors.New("dungeon instance id is required")
	}
	return s.repo.Update(inst.ID, inst)
}

func (s *dungeonInstancesService) Delete(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("dungeon instance id is required")
	}
	return s.repo.Delete(id)
}
