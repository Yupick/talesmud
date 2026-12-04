package service

import (
	"errors"
	"fmt"

	"github.com/talesmud/talesmud/pkg/entities/settings"
	r "github.com/talesmud/talesmud/pkg/repository"
)

const defaultDungeonInstanceTTLMinutes = 30

// ServerSettingsService provides business logic for server settings.
type ServerSettingsService interface {
	Get() (*settings.ServerSettings, error)
	Update(s *settings.ServerSettings) error
}

type serverSettingsService struct {
	repo r.ServerSettingsRepository
}

// NewServerSettingsService creates a new server settings service.
func NewServerSettingsService(repo r.ServerSettingsRepository) ServerSettingsService {
	return &serverSettingsService{repo: repo}
}

func (srv *serverSettingsService) Get() (*settings.ServerSettings, error) {
	return srv.repo.Get()
}

func (srv *serverSettingsService) Update(s *settings.ServerSettings) error {
	if err := ValidateServerSettings(s); err != nil {
		return err
	}
	return srv.repo.Upsert(s)
}

// ValidateServerSettings enforces the dungeon runtime limits. Caps accept 0
// (unlimited) but not negatives. A zero TTL is normalized to the 30 minute
// default; a negative TTL is rejected.
func ValidateServerSettings(s *settings.ServerSettings) error {
	if s == nil {
		return errors.New("server settings are required")
	}
	if s.MaxDungeonInstances < 0 {
		return fmt.Errorf("maxDungeonInstances must be >= 0")
	}
	if s.MaxDungeonPlayersPerInstance < 0 {
		return fmt.Errorf("maxDungeonPlayersPerInstance must be >= 0")
	}
	if s.DungeonInstanceTTLMinutes < 0 {
		return fmt.Errorf("dungeonInstanceTTLMinutes must be >= 0")
	}
	if s.DungeonInstanceTTLMinutes == 0 {
		s.DungeonInstanceTTLMinutes = defaultDungeonInstanceTTLMinutes
	}
	return nil
}
