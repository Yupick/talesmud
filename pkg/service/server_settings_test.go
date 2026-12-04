package service

import (
	"testing"

	"github.com/talesmud/talesmud/pkg/entities/settings"
)

func TestValidateServerSettingsDungeonLimits(t *testing.T) {
	cfg := settings.NewDefaultServerSettings()
	cfg.DungeonInstanceTTLMinutes = 0
	if err := ValidateServerSettings(cfg); err != nil {
		t.Fatalf("defaults should validate: %v", err)
	}
	if cfg.DungeonInstanceTTLMinutes != defaultDungeonInstanceTTLMinutes {
		t.Fatalf("zero TTL should normalize to %d, got %d", defaultDungeonInstanceTTLMinutes, cfg.DungeonInstanceTTLMinutes)
	}

	for name, mutate := range map[string]func(*settings.ServerSettings){
		"negative instances": func(s *settings.ServerSettings) { s.MaxDungeonInstances = -1 },
		"negative players":   func(s *settings.ServerSettings) { s.MaxDungeonPlayersPerInstance = -1 },
		"negative ttl":       func(s *settings.ServerSettings) { s.DungeonInstanceTTLMinutes = -1 },
	} {
		t.Run(name, func(t *testing.T) {
			bad := settings.NewDefaultServerSettings()
			mutate(bad)
			if err := ValidateServerSettings(bad); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}

	unlimited := settings.NewDefaultServerSettings()
	unlimited.MaxDungeonInstances = 0
	unlimited.MaxDungeonPlayersPerInstance = 0
	unlimited.DungeonInstanceTTLMinutes = 5
	if err := ValidateServerSettings(unlimited); err != nil {
		t.Fatalf("zero caps are unlimited: %v", err)
	}
}
