package repository

import (
	"database/sql"
	"errors"
	"time"

	dbpkg "github.com/talesmud/talesmud/pkg/db"
	dbsqlite "github.com/talesmud/talesmud/pkg/db/sqlite"
	e "github.com/talesmud/talesmud/pkg/entities"
	"github.com/talesmud/talesmud/pkg/entities/dungeons"
)

// sqliteDungeonInstancesRepository persists live dungeon instances (FASE 5.1)
// in the dungeon_instances table (id, data JSON), following the repo-wide JSON
// pattern.
type sqliteDungeonInstancesRepository struct {
	*sqliteGenericRepo
	db *sql.DB
}

// NewSQLiteDungeonInstancesRepository creates a new SQLite-backed dungeon
// instance repository.
func NewSQLiteDungeonInstancesRepository(client *dbsqlite.Client) DungeonInstancesRepository {
	conn := client.DB()
	return &sqliteDungeonInstancesRepository{
		sqliteGenericRepo: newSQLiteGenericRepo(conn, "dungeon_instances", func() interface{} {
			return &dungeons.DungeonInstance{}
		}),
		db: conn,
	}
}

func (repo *sqliteDungeonInstancesRepository) Drop() error {
	return repo.sqliteGenericRepo.DropCollection()
}

// Create persists a new instance. It generates an ID and stamps CreatedAt when
// missing.
func (repo *sqliteDungeonInstancesRepository) Create(inst *dungeons.DungeonInstance) (*dungeons.DungeonInstance, error) {
	if inst == nil {
		return nil, errors.New("dungeon instance is nil")
	}
	if inst.Entity == nil {
		inst.Entity = e.NewEntity()
	}
	if inst.CreatedAt.IsZero() {
		inst.CreatedAt = time.Now().UTC()
	}
	if inst.Status == "" {
		inst.Status = dungeons.InstanceStatusActive
	}
	result, err := repo.sqliteGenericRepo.Store(inst)
	if err != nil {
		return nil, err
	}
	return result.(*dungeons.DungeonInstance), nil
}

// Update replaces the instance stored under id.
func (repo *sqliteDungeonInstancesRepository) Update(id string, inst *dungeons.DungeonInstance) error {
	if inst == nil {
		return errors.New("dungeon instance is nil")
	}
	if inst.Entity == nil {
		inst.Entity = e.NewEntity()
	}
	inst.Entity.ID = id
	return repo.sqliteGenericRepo.Update(inst, id)
}

func (repo *sqliteDungeonInstancesRepository) FindByID(id string) (*dungeons.DungeonInstance, error) {
	result, err := repo.sqliteGenericRepo.FindByID(id)
	if err != nil {
		return nil, err
	}
	return result.(*dungeons.DungeonInstance), nil
}

func (repo *sqliteDungeonInstancesRepository) FindAll() ([]*dungeons.DungeonInstance, error) {
	return collectRepo[dungeons.DungeonInstance](repo.sqliteGenericRepo, nil)
}

func (repo *sqliteDungeonInstancesRepository) FindByDungeonID(dungeonID string) ([]*dungeons.DungeonInstance, error) {
	return collectRepo[dungeons.DungeonInstance](repo.sqliteGenericRepo, dbpkg.NewQueryParams(
		dbpkg.QueryParam{Key: "dungeonId", Value: dungeonID},
	))
}

func (repo *sqliteDungeonInstancesRepository) FindActive() ([]*dungeons.DungeonInstance, error) {
	return collectRepo[dungeons.DungeonInstance](repo.sqliteGenericRepo, dbpkg.NewQueryParams(
		dbpkg.QueryParam{Key: "status", Value: dungeons.InstanceStatusActive},
	))
}

func (repo *sqliteDungeonInstancesRepository) Delete(id string) error {
	return repo.sqliteGenericRepo.Delete(id)
}

var _ DungeonInstancesRepository = (*sqliteDungeonInstancesRepository)(nil)
