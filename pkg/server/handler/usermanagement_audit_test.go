package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/talesmud/talesmud/pkg/entities"
	"github.com/talesmud/talesmud/pkg/entities/audit"
	"github.com/talesmud/talesmud/pkg/service"
)

// recordingAuditService is a test double for service.AuditService.
type recordingAuditService struct {
	records []service.AuditRecord
	calls   int
	err     error
}

func (s *recordingAuditService) Record(in service.AuditRecord) (*audit.Entry, error) {
	s.calls++
	if s.err != nil {
		return nil, s.err
	}
	s.records = append(s.records, in)
	return &audit.Entry{ID: "audit-1", Action: in.Action, Source: in.Source}, nil
}

func (s *recordingAuditService) Get(string) (*audit.Entry, error) {
	return nil, errors.New("not found")
}
func (s *recordingAuditService) List(string, string, int) ([]*audit.Entry, error) {
	return nil, nil
}
func (s *recordingAuditService) LoadRaw(string, string) (json.RawMessage, error) { return nil, nil }
func (s *recordingAuditService) UndoCRUD(string, service.AuditActor) (*audit.Entry, error) {
	return nil, errors.New("not implemented")
}
func (s *recordingAuditService) MarkUndone(string, string) error { return nil }

type failingDeleteUsersService struct {
	service.UsersService
}

func (s *failingDeleteUsersService) Delete(string) error {
	return errors.New("storage unavailable at secret@example.com")
}

func assertAuditSnapshot(t *testing.T, raw json.RawMessage, want map[string]any) {
	t.Helper()
	if want == nil {
		trimmed := strings.TrimSpace(string(raw))
		if trimmed != "" && trimmed != "null" {
			t.Fatalf("expected empty audit snapshot, got %s", trimmed)
		}
		return
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		t.Fatalf("expected audit snapshot %v, got empty", want)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("decode audit snapshot %s: %v", trimmed, err)
	}
	for key := range got {
		if key != "id" && key != "role" && key != "isBanned" {
			t.Fatalf("audit snapshot contains unexpected field %q: %s", key, trimmed)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("audit snapshot fields %v, want %v", got, want)
	}
	for key, expected := range want {
		if got[key] != expected {
			t.Fatalf("audit snapshot %q = %v, want %v (%s)", key, got[key], expected, trimmed)
		}
	}
}

func assertNoAuditPII(t *testing.T, payload []byte) {
	t.Helper()
	for _, secret := range []string{
		"target.user@example.com",
		"banned@example.com",
		"$argon2id$",
		"auth0|target-refid",
		"target-login-secret",
		"Private Target Name",
		"TargetNickSecret",
		"bannedEmail",
		"passwordHash",
		"sessionVersion",
	} {
		if strings.Contains(string(payload), secret) {
			t.Fatalf("audit row leaked %q: %s", secret, payload)
		}
	}
}

func newAuditTestFixture(t *testing.T) (service.Facade, *entities.User, *entities.User) {
	t.Helper()
	facade := testFacade(t)
	admin := testUser("admin-1", "auth0|admin-1", entities.RoleAdmin)
	admin.Nickname = "Admin"
	createdAdmin, err := facade.UsersService().Create(admin)
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}

	target := testUser("target-1", "auth0|target-refid", entities.RolePlayer)
	target.Email = "target.user@example.com"
	target.PasswordHash = "$argon2id$v=19$m=65536,t=3,p=2$c2FsdHNhbHRzYWx0$aGFzaGhhc2hoYXNo"
	target.Username = "target-login-secret"
	target.Name = "Private Target Name"
	target.Nickname = "TargetNickSecret"
	target.BannedEmail = "banned@example.com"
	target.SessionVersion = 9
	createdTarget, err := facade.UsersService().Create(target)
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	return facade, createdAdmin, createdTarget
}

func expectedUserSnapshot(id, role string, banned bool) map[string]any {
	return map[string]any{"id": id, "role": role, "isBanned": banned}
}

func TestAdminUserMutationsRecordSafeAuditEntries(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		action      string
		method      string
		body        any
		handler     func(*UserManagementHandler) gin.HandlerFunc
		startBanned bool
		wantBefore  func(string) map[string]any
		wantAfter   func(string) map[string]any
		checkState  func(t *testing.T, facade service.Facade, targetID string)
	}{
		{
			action:     "update-role",
			method:     http.MethodPut,
			body:       gin.H{"role": entities.RoleCreator},
			handler:    func(h *UserManagementHandler) gin.HandlerFunc { return h.UpdateUserRole },
			wantBefore: func(id string) map[string]any { return expectedUserSnapshot(id, entities.RolePlayer, false) },
			wantAfter:  func(id string) map[string]any { return expectedUserSnapshot(id, entities.RoleCreator, false) },
			checkState: func(t *testing.T, facade service.Facade, targetID string) {
				user, err := facade.UsersService().FindByID(targetID)
				if err != nil || user.Role != entities.RoleCreator {
					t.Fatalf("expected creator role, got %+v %v", user, err)
				}
			},
		},
		{
			action:     "ban",
			method:     http.MethodPost,
			handler:    func(h *UserManagementHandler) gin.HandlerFunc { return h.BanUser },
			wantBefore: nil,
			wantAfter:  func(id string) map[string]any { return expectedUserSnapshot(id, entities.RolePlayer, true) },
			checkState: func(t *testing.T, facade service.Facade, targetID string) {
				user, err := facade.UsersService().FindByID(targetID)
				if err != nil || !user.IsBanned || user.BannedEmail != "target.user@example.com" {
					t.Fatalf("expected banned user with stored email, got %+v %v", user, err)
				}
			},
		},
		{
			action:      "unban",
			method:      http.MethodPost,
			handler:     func(h *UserManagementHandler) gin.HandlerFunc { return h.UnbanUser },
			startBanned: true,
			wantBefore:  nil,
			wantAfter:   func(id string) map[string]any { return expectedUserSnapshot(id, entities.RolePlayer, false) },
			checkState: func(t *testing.T, facade service.Facade, targetID string) {
				user, err := facade.UsersService().FindByID(targetID)
				if err != nil || user.IsBanned {
					t.Fatalf("expected unbanned user, got %+v %v", user, err)
				}
			},
		},
		{
			action:     "delete",
			method:     http.MethodDelete,
			handler:    func(h *UserManagementHandler) gin.HandlerFunc { return h.DeleteUser },
			wantBefore: func(id string) map[string]any { return expectedUserSnapshot(id, entities.RolePlayer, false) },
			wantAfter:  nil,
			checkState: func(t *testing.T, facade service.Facade, targetID string) {
				if _, err := facade.UsersService().FindByID(targetID); err == nil {
					t.Fatal("expected user to be deleted")
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.action, func(t *testing.T) {
			facade, admin, target := newAuditTestFixture(t)
			if tt.startBanned {
				target.IsBanned = true
				if err := facade.UsersService().Update(target.RefID, target); err != nil {
					t.Fatalf("set up banned target: %v", err)
				}
			}
			spy := &recordingAuditService{}
			h := &UserManagementHandler{
				Service:      facade.UsersService(),
				AuditService: spy,
			}

			params := gin.Params{{Key: "id", Value: target.ID}}
			rec := performHandlerRequest(tt.method, "/api/admin/users/"+target.ID+"/"+tt.action, tt.body, admin, params, tt.handler(h))
			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
			}
			if len(spy.records) != 1 {
				t.Fatalf("expected 1 audit record, got %d", len(spy.records))
			}
			entry := spy.records[0]
			if entry.Actor != (service.AuditActor{UserID: admin.ID, Name: "Admin"}) {
				t.Fatalf("unexpected audit actor: %+v", entry.Actor)
			}
			if entry.Action != tt.action || entry.EntityType != "users" || entry.EntityID != target.ID || entry.Source != audit.SourceOps {
				t.Fatalf("unexpected audit record: %+v", entry)
			}
			if entry.Summary == "" {
				t.Fatal("expected non-empty audit summary")
			}
			var wantBefore, wantAfter map[string]any
			if tt.wantBefore != nil {
				wantBefore = tt.wantBefore(target.ID)
			}
			if tt.wantAfter != nil {
				wantAfter = tt.wantAfter(target.ID)
			}
			assertAuditSnapshot(t, entry.Before, wantBefore)
			assertAuditSnapshot(t, entry.After, wantAfter)
			payload, err := json.Marshal(entry)
			if err != nil {
				t.Fatal(err)
			}
			assertNoAuditPII(t, payload)

			tt.checkState(t, facade, target.ID)
		})
	}
}

func TestAdminUserMutationsPersistToFacadeAuditService(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facade, admin, target := newAuditTestFixture(t)
	h := &UserManagementHandler{
		Service:      facade.UsersService(),
		AuditService: facade.AuditService(),
	}

	params := gin.Params{{Key: "id", Value: target.ID}}
	rec := performHandlerRequest(http.MethodPut, "/api/admin/users/"+target.ID+"/role", gin.H{
		"role": entities.RoleCreator,
	}, admin, params, h.UpdateUserRole)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	rows, err := facade.AuditService().List("users", target.ID, 10)
	if err != nil {
		t.Fatalf("list audit: %v", err)
	}
	if len(rows) != 1 || rows[0].Action != "update-role" || rows[0].Source != audit.SourceOps {
		t.Fatalf("expected persisted update-role ops row, got %#v", rows)
	}
	payload, err := json.Marshal(rows[0])
	if err != nil {
		t.Fatal(err)
	}
	assertNoAuditPII(t, payload)
}

func TestAdminUserMutationFailuresAreNotAudited(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facade, admin, target := newAuditTestFixture(t)
	spy := &recordingAuditService{}
	h := &UserManagementHandler{Service: facade.UsersService(), AuditService: spy}

	params := gin.Params{{Key: "id", Value: target.ID}}
	missing := gin.Params{{Key: "id", Value: "missing-user"}}
	adminParams := gin.Params{{Key: "id", Value: admin.ID}}

	tests := []struct {
		name    string
		method  string
		body    any
		params  gin.Params
		handler gin.HandlerFunc
		status  int
	}{
		{"role missing body", http.MethodPut, gin.H{}, params, h.UpdateUserRole, http.StatusBadRequest},
		{"role invalid value", http.MethodPut, gin.H{"role": "admin"}, params, h.UpdateUserRole, http.StatusBadRequest},
		{"role unknown user", http.MethodPut, gin.H{"role": entities.RoleCreator}, missing, h.UpdateUserRole, http.StatusBadRequest},
		{"ban unknown user", http.MethodPost, nil, missing, h.BanUser, http.StatusBadRequest},
		{"ban admin", http.MethodPost, nil, adminParams, h.BanUser, http.StatusBadRequest},
		{"unban unknown user", http.MethodPost, nil, missing, h.UnbanUser, http.StatusBadRequest},
		{"delete unknown user", http.MethodDelete, nil, missing, h.DeleteUser, http.StatusNotFound},
		{"delete admin", http.MethodDelete, nil, adminParams, h.DeleteUser, http.StatusBadRequest},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := performHandlerRequest(tt.method, "/api/admin/users/"+tt.params[0].Value, tt.body, admin, tt.params, tt.handler)
			if rec.Code != tt.status {
				t.Fatalf("expected %d, got %d body=%s", tt.status, rec.Code, rec.Body.String())
			}
			if len(spy.records) != 0 {
				t.Fatalf("failed mutation must not be audited, got %+v", spy.records)
			}
			for _, secret := range []string{"target.user@example.com", "$argon2id$"} {
				if strings.Contains(rec.Body.String(), secret) {
					t.Fatalf("error response leaked %q: %s", secret, rec.Body.String())
				}
			}
		})
	}

	if _, err := facade.UsersService().FindByID(admin.ID); err != nil {
		t.Fatalf("admin delete must remain blocked: %v", err)
	}
	if _, err := facade.UsersService().FindByID(target.ID); err != nil {
		t.Fatalf("target should remain intact: %v", err)
	}

	// A 500 during delete must also leave no audit row and no secret in the error body.
	failing := &UserManagementHandler{
		Service:      &failingDeleteUsersService{UsersService: facade.UsersService()},
		AuditService: spy,
	}
	rec := performHandlerRequest(http.MethodDelete, "/api/admin/users/"+target.ID, nil, admin, params, failing.DeleteUser)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d body=%s", rec.Code, rec.Body.String())
	}
	if len(spy.records) != 0 {
		t.Fatalf("failed delete must not be audited, got %+v", spy.records)
	}
	if strings.Contains(rec.Body.String(), "secret@example.com") || strings.Contains(rec.Body.String(), "storage unavailable") {
		t.Fatalf("error response leaked internal detail: %s", rec.Body.String())
	}
}

func TestAdminUserMutationsDegradeGracefullyWhenAuditUnavailable(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name         string
		auditService service.AuditService
		wantCalls    int
	}{
		{name: "nil audit service", auditService: nil, wantCalls: 0},
		{name: "failing audit service", auditService: &recordingAuditService{err: errors.New("audit db unavailable")}, wantCalls: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			facade, admin, target := newAuditTestFixture(t)
			spy, _ := tt.auditService.(*recordingAuditService)
			var onBanCalls []string
			h := &UserManagementHandler{
				Service:      facade.UsersService(),
				AuditService: tt.auditService,
				OnBan: func(userID string) {
					onBanCalls = append(onBanCalls, userID)
				},
			}
			params := gin.Params{{Key: "id", Value: target.ID}}

			rec := performHandlerRequest(http.MethodPut, "/api/admin/users/"+target.ID+"/role", gin.H{
				"role": entities.RoleCreator,
			}, admin, params, h.UpdateUserRole)
			if rec.Code != http.StatusOK {
				t.Fatalf("role: expected 200, got %d body=%s", rec.Code, rec.Body.String())
			}
			updated, err := facade.UsersService().FindByID(target.ID)
			if err != nil || updated.Role != entities.RoleCreator {
				t.Fatalf("role mutation must not be reverted: %+v %v", updated, err)
			}

			rec = performHandlerRequest(http.MethodPost, "/api/admin/users/"+target.ID+"/ban", nil, admin, params, h.BanUser)
			if rec.Code != http.StatusOK {
				t.Fatalf("ban: expected 200, got %d body=%s", rec.Code, rec.Body.String())
			}
			if len(onBanCalls) != 1 || onBanCalls[0] != target.ID {
				t.Fatalf("OnBan must still run after ban, got %v", onBanCalls)
			}
			banned, err := facade.UsersService().FindByID(target.ID)
			if err != nil || !banned.IsBanned {
				t.Fatalf("ban mutation must not be reverted: %+v %v", banned, err)
			}

			rec = performHandlerRequest(http.MethodPost, "/api/admin/users/"+target.ID+"/unban", nil, admin, params, h.UnbanUser)
			if rec.Code != http.StatusOK {
				t.Fatalf("unban: expected 200, got %d body=%s", rec.Code, rec.Body.String())
			}
			unbanned, err := facade.UsersService().FindByID(target.ID)
			if err != nil || unbanned.IsBanned {
				t.Fatalf("unban mutation must not be reverted: %+v %v", unbanned, err)
			}

			rec = performHandlerRequest(http.MethodDelete, "/api/admin/users/"+target.ID, nil, admin, params, h.DeleteUser)
			if rec.Code != http.StatusOK {
				t.Fatalf("delete: expected 200, got %d body=%s", rec.Code, rec.Body.String())
			}
			if _, err := facade.UsersService().FindByID(target.ID); err == nil {
				t.Fatal("delete mutation must not be reverted")
			}

			if spy != nil {
				if spy.calls != tt.wantCalls*4 {
					t.Fatalf("expected %d Record calls, got %d", tt.wantCalls*4, spy.calls)
				}
				if len(spy.records) != 0 {
					t.Fatalf("expected no stored audit entries, got %+v", spy.records)
				}
			}
		})
	}
}
