package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hearth/internal/config"
	"hearth/internal/mods"
	"hearth/internal/panel"
)

type updateTestService struct {
	status       panel.PanelUpdateStatus
	request      panel.PanelUpdateRequest
	result       *panel.PanelUpdateResult
	acknowledged bool
}

type dstWorldSettingsTestService struct {
	*panel.DemoService
	patch panel.DSTWorldSettingsPatch
}

type modInventoryTestService struct {
	*panel.DemoService
	lookupReference string
	installRequest  mods.PackageInstallRequest
	packageContents string
	planRequest     mods.MutationRequest
	applyRequest    mods.MutationRequest
}

func (s *modInventoryTestService) ModInventory(gameID string) (mods.Inventory, error) {
	if gameID != "palworld" {
		return mods.Inventory{}, panel.ErrNotFound
	}
	return mods.Inventory{
		GameID: "palworld", Revision: "mods-revision", Managed: true,
		Mods: []mods.Descriptor{{
			ID: "ServerTools", GameID: "palworld", Name: "Server Tools",
			Source: mods.SourceOfficialPackage, SourceReference: "Mods/Workshop/1",
			Version: "2.1.0", Enabled: true, Ownership: mods.OwnershipExternal,
			Compatibility: mods.CompatibilitySupported, Dependencies: []string{}, Warnings: []string{},
		}},
		Warnings: []string{}, ScannedAt: time.Date(2026, 8, 18, 12, 0, 0, 0, time.UTC),
	}, nil
}

func (s *modInventoryTestService) LookupWorkshopItem(_ context.Context, gameID, reference string) (mods.WorkshopItem, error) {
	if gameID != "palworld" {
		return mods.WorkshopItem{}, panel.ErrNotFound
	}
	s.lookupReference = reference
	return mods.WorkshopItem{
		ID: "3625223587", AppID: "1623730", Title: "UE4SS Experimental (Palworld)",
		WorkshopURL: "https://steamcommunity.com/sharedfiles/filedetails/?id=3625223587",
	}, nil
}

func (s *modInventoryTestService) InstallWorkshopPackage(
	_ context.Context,
	gameID string,
	request mods.PackageInstallRequest,
) (mods.Inventory, error) {
	if gameID != "palworld" {
		return mods.Inventory{}, panel.ErrNotFound
	}
	data, err := io.ReadAll(request.Package)
	if err != nil {
		return mods.Inventory{}, err
	}
	s.installRequest, s.packageContents = request, string(data)
	return s.ModInventory(gameID)
}

func (s *modInventoryTestService) PlanModChange(
	_ context.Context,
	gameID string,
	request mods.MutationRequest,
) (mods.Plan, error) {
	if gameID != "palworld" {
		return mods.Plan{}, panel.ErrNotFound
	}
	s.planRequest = request
	return mods.Plan{
		GameID: gameID, InventoryRevision: request.InventoryRevision,
		Changes: []mods.Change{{
			Action: request.Action, ModID: request.ModID, RequiresStopped: request.Action != mods.ActionAdopt,
			RequiresBackup: request.Action != mods.ActionAdopt, Warnings: []string{},
		}},
		CreatedAt: time.Date(2026, 8, 21, 12, 0, 0, 0, time.UTC),
	}, nil
}

func (s *modInventoryTestService) ApplyModChange(
	_ context.Context,
	gameID string,
	request mods.MutationRequest,
) (mods.MutationResult, error) {
	if gameID != "palworld" {
		return mods.MutationResult{}, panel.ErrNotFound
	}
	s.applyRequest = request
	plan, err := s.PlanModChange(context.Background(), gameID, request)
	if err != nil {
		return mods.MutationResult{}, err
	}
	return mods.MutationResult{Plan: plan, ActivityID: "pal-mod-test"}, nil
}

func (s *dstWorldSettingsTestService) DSTWorldSettings() (panel.DSTWorldSettings, error) {
	return panel.DSTWorldSettings{
		Version: "1.0", Revision: "world-revision",
		Shards: []panel.DSTWorldShard{{ID: "master", Name: "地表世界", Groups: []panel.SettingGroup{}}},
	}, nil
}

func (s *dstWorldSettingsTestService) UpdateDSTWorldSettings(patch panel.DSTWorldSettingsPatch) (panel.DSTWorldSettings, error) {
	s.patch = patch
	return s.DSTWorldSettings()
}

func (s *updateTestService) UpdateStatus() panel.PanelUpdateStatus { return s.status }
func (s *updateTestService) CheckForUpdate(context.Context) (panel.PanelUpdateStatus, error) {
	return s.status, nil
}
func (s *updateTestService) ApplyUpdate(request panel.PanelUpdateRequest) (panel.PanelUpdateStatus, error) {
	s.request = request
	return s.status, nil
}
func (s *updateTestService) ConsumeUpdateResult() *panel.PanelUpdateResult { return s.result }
func (s *updateTestService) CompleteUpdateResultImport(success bool) error {
	s.acknowledged = success
	return nil
}

func TestPanelUpdateIsAdminOnlyConfirmedAndAudited(t *testing.T) {
	updates := &updateTestService{status: panel.PanelUpdateStatus{
		CurrentVersion: "1.1.0", LatestVersion: "1.2.0", Channel: "stable",
		State: "ready", Stage: "发现新版本", Progress: 100, UpdateAvailable: true, CanApply: true,
	}}
	handler, err := NewWithUpdates(config.Config{AdminPassword: "correct"}, panel.NewDemoService(), updates)
	if err != nil {
		t.Fatal(err)
	}
	unauthorized := requestForTest(t, handler, http.MethodGet, "/api/v1/system/update", "", nil)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized update status = %d", unauthorized.Code)
	}
	cookie := loginTestHandler(t, handler)
	checked := requestForTest(t, handler, http.MethodPost, "/api/v1/system/update/check", "", cookie)
	if checked.Code != http.StatusOK {
		t.Fatalf("check update = %d %s", checked.Code, checked.Body.String())
	}
	applied := requestForTest(t, handler, http.MethodPost, "/api/v1/system/update/apply", `{"version":"1.2.0","confirm":true}`, cookie)
	if applied.Code != http.StatusAccepted {
		t.Fatalf("apply update = %d %s", applied.Code, applied.Body.String())
	}
	if updates.request.ActorRole != roleAdmin || updates.request.ActorCredentialID == "" || updates.request.ActorIP != "192.0.2.1" {
		t.Fatalf("update actor not bound by server: %+v", updates.request)
	}
	audit := requestForTest(t, handler, http.MethodGet, "/api/v1/access/operation-audit", "", cookie)
	if !strings.Contains(audit.Body.String(), operationEventPanelUpdateStarted) || !strings.Contains(audit.Body.String(), operationEventPanelUpdateChecked) {
		t.Fatalf("panel update audit = %s", audit.Body.String())
	}
}

func TestPanelUpdateResultIsImportedAndAcknowledged(t *testing.T) {
	updates := &updateTestService{result: &panel.PanelUpdateResult{
		State: "rolled_back", Version: "1.2.0", PreviousVersion: "1.1.0", Message: "health timeout",
		ActorCredentialID: "ADMIN", ActorRole: roleAdmin, ActorIP: "192.0.2.1",
	}}
	handler, err := NewWithUpdates(config.Config{AdminPassword: "correct"}, panel.NewDemoService(), updates)
	if err != nil {
		t.Fatal(err)
	}
	if !updates.acknowledged {
		t.Fatal("update result was not acknowledged after audit persistence")
	}
	cookie := loginTestHandler(t, handler)
	audit := requestForTest(t, handler, http.MethodGet, "/api/v1/access/operation-audit", "", cookie)
	if !strings.Contains(audit.Body.String(), operationEventPanelUpdateRolledBack) || !strings.Contains(audit.Body.String(), "health timeout") {
		t.Fatalf("panel update result audit = %s", audit.Body.String())
	}
}

func TestDSTTokenRouteIsAdminOnlyAndScoped(t *testing.T) {
	handler, err := New(config.Config{AdminPassword: "correct"}, panel.NewDemoService())
	if err != nil {
		t.Fatal(err)
	}
	unauthorized := requestForTest(t, handler, http.MethodPut, "/api/v1/system/games/dont-starve-together/cluster-token", `{"token":"secret"}`, nil)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous token update status = %d", unauthorized.Code)
	}
	cookie := loginTestHandler(t, handler)
	wrongGame := requestForTest(t, handler, http.MethodPut, "/api/v1/system/games/palworld/cluster-token", `{"token":"secret"}`, cookie)
	if wrongGame.Code != http.StatusNotFound {
		t.Fatalf("wrong game token update status = %d", wrongGame.Code)
	}
	unsupported := requestForTest(t, handler, http.MethodPut, "/api/v1/system/games/dont-starve-together/cluster-token", `{"token":"secret"}`, cookie)
	if unsupported.Code != http.StatusBadRequest || strings.Contains(unsupported.Body.String(), "secret") {
		t.Fatalf("unsupported token update = %d %s", unsupported.Code, unsupported.Body.String())
	}
}

func TestDSTWorldSettingsRouteIsAdminOnlyAndAudited(t *testing.T) {
	service := &dstWorldSettingsTestService{DemoService: panel.NewDemoService()}
	handler, err := New(config.Config{AdminPassword: "correct"}, service)
	if err != nil {
		t.Fatal(err)
	}
	unauthorized := requestForTest(t, handler, http.MethodGet, "/api/v1/games/dont-starve-together/world-settings", "", nil)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous world settings status = %d", unauthorized.Code)
	}
	cookie := loginTestHandler(t, handler)
	read := requestForTest(t, handler, http.MethodGet, "/api/v1/games/dont-starve-together/world-settings", "", cookie)
	if read.Code != http.StatusOK || !strings.Contains(read.Body.String(), "world-revision") {
		t.Fatalf("read world settings = %d %s", read.Code, read.Body.String())
	}
	updated := requestForTest(
		t, handler, http.MethodPatch, "/api/v1/games/dont-starve-together/world-settings",
		`{"revision":"world-revision","changes":{"master.world.world_size":"huge"}}`, cookie,
	)
	if updated.Code != http.StatusOK || service.patch.Revision != "world-revision" || service.patch.Changes["master.world.world_size"] != "huge" {
		t.Fatalf("update world settings = %d body=%s patch=%#v", updated.Code, updated.Body.String(), service.patch)
	}
	audit := requestForTest(t, handler, http.MethodGet, "/api/v1/access/operation-audit", "", cookie)
	if audit.Code != http.StatusOK || !strings.Contains(audit.Body.String(), operationEventDSTConfigUpdated) {
		t.Fatalf("world settings audit = %d %s", audit.Code, audit.Body.String())
	}
}

func TestLoginAndAuthenticatedOverview(t *testing.T) {
	handler := newTestHandler(t, config.Config{AdminPassword: "correct"})

	session := httptest.NewRecorder()
	handler.ServeHTTP(session, httptest.NewRequest(http.MethodGet, "/api/v1/session", nil))
	var anonymous struct {
		Authenticated bool   `json:"authenticated"`
		Version       string `json:"version"`
	}
	if err := json.Unmarshal(session.Body.Bytes(), &anonymous); err != nil {
		t.Fatalf("decode anonymous session: %v", err)
	}
	if session.Code != http.StatusOK || anonymous.Authenticated || anonymous.Version == "" {
		t.Fatalf("anonymous session status = %d body = %s", session.Code, session.Body.String())
	}

	unauthorized := httptest.NewRecorder()
	handler.ServeHTTP(unauthorized, httptest.NewRequest(http.MethodGet, "/api/v1/overview", nil))
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d", unauthorized.Code)
	}

	body, _ := json.Marshal(map[string]string{"password": "correct"})
	loginRequest := httptest.NewRequest(http.MethodPost, "/api/v1/session", bytes.NewReader(body))
	loginRequest.Header.Set("Content-Type", "application/json")
	login := httptest.NewRecorder()
	handler.ServeHTTP(login, loginRequest)
	if login.Code != http.StatusOK {
		t.Fatalf("login status = %d body = %s", login.Code, login.Body.String())
	}
	cookies := login.Result().Cookies()
	sessionCookie := cookieNamed(cookies, "hearth_session")
	if sessionCookie == nil || cookieNamed(cookies, deviceCookieName) == nil {
		t.Fatalf("login cookies = %#v", cookies)
	}

	overviewRequest := httptest.NewRequest(http.MethodGet, "/api/v1/overview", nil)
	overviewRequest.AddCookie(sessionCookie)
	overview := httptest.NewRecorder()
	handler.ServeHTTP(overview, overviewRequest)
	if overview.Code != http.StatusOK {
		t.Fatalf("overview status = %d body = %s", overview.Code, overview.Body.String())
	}
}

func TestOverviewExposesOnlyOnlinePlayerDisplayNames(t *testing.T) {
	handler := newTestHandler(t, config.Config{AdminPassword: "correct"})
	cookie := loginTestHandler(t, handler)
	request := httptest.NewRequest(http.MethodGet, "/api/v1/overview", nil)
	request.AddCookie(cookie)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("overview status = %d body = %s", response.Code, response.Body.String())
	}
	body := response.Body.String()
	if !strings.Contains(body, `"players":[{"name":"Moss"},{"name":"Nia"}]`) {
		t.Fatalf("overview player names missing: %s", body)
	}
	for _, sensitiveField := range []string{"accountName", "playerId", "userId"} {
		if strings.Contains(body, sensitiveField) {
			t.Fatalf("overview exposed %s: %s", sensitiveField, body)
		}
	}
}

func TestGameManagementIsAdminAuthenticatedAndShowsDST(t *testing.T) {
	handler := newTestHandler(t, config.Config{AdminPassword: "correct"})
	unauthorized := httptest.NewRecorder()
	handler.ServeHTTP(unauthorized, httptest.NewRequest(http.MethodGet, "/api/v1/system/management", nil))
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d", unauthorized.Code)
	}
	cookie := loginTestHandler(t, handler)
	request := httptest.NewRequest(http.MethodGet, "/api/v1/system/management", nil)
	request.AddCookie(cookie)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("management status = %d body = %s", response.Code, response.Body.String())
	}
	body := response.Body.String()
	if !strings.Contains(body, `"id":"palworld"`) ||
		!strings.Contains(body, `"id":"dont-starve-together"`) ||
		!strings.Contains(body, `"support":"available"`) {
		t.Fatalf("management body = %s", body)
	}
}

func TestPalworldModInventoryIsAdminOnlyAndReadOnly(t *testing.T) {
	service := &modInventoryTestService{DemoService: panel.NewDemoService()}
	handler, err := New(config.Config{AdminPassword: "correct"}, service)
	if err != nil {
		t.Fatal(err)
	}
	unauthorized := requestForTest(t, handler, http.MethodGet, "/api/v1/games/palworld/mods", "", nil)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous mod inventory status = %d", unauthorized.Code)
	}
	cookie := loginTestHandler(t, handler)
	response := requestForTest(t, handler, http.MethodGet, "/api/v1/games/palworld/mods", "", cookie)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"revision":"mods-revision"`) ||
		!strings.Contains(response.Body.String(), `"compatibility":"supported"`) ||
		!strings.Contains(response.Body.String(), `"warnings":[]`) {
		t.Fatalf("mod inventory = %d %s", response.Code, response.Body.String())
	}
	unsupported := requestForTest(t, handler, http.MethodGet, "/api/v1/games/dont-starve-together/mods", "", cookie)
	if unsupported.Code != http.StatusNotFound {
		t.Fatalf("DST mod inventory status = %d body = %s", unsupported.Code, unsupported.Body.String())
	}
}

func TestPalworldWorkshopLookupAndInstallAreAdminOnlyConfirmedAndAudited(t *testing.T) {
	service := &modInventoryTestService{DemoService: panel.NewDemoService()}
	handler, err := New(config.Config{AdminPassword: "correct"}, service)
	if err != nil {
		t.Fatal(err)
	}
	unauthorized := requestForTest(
		t, handler, http.MethodPost, "/api/v1/games/palworld/mods/workshop/lookup",
		`{"reference":"3625223587"}`, nil,
	)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous lookup status = %d", unauthorized.Code)
	}
	cookie := loginTestHandler(t, handler)
	lookup := requestForTest(
		t, handler, http.MethodPost, "/api/v1/games/palworld/mods/workshop/lookup",
		`{"reference":"3625223587"}`, cookie,
	)
	if lookup.Code != http.StatusOK || service.lookupReference != "3625223587" ||
		!strings.Contains(lookup.Body.String(), "UE4SS Experimental") {
		t.Fatalf("lookup = %d %s reference=%q", lookup.Code, lookup.Body.String(), service.lookupReference)
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("workshopId", "https://steamcommunity.com/sharedfiles/filedetails/?id=3625223587&extra=omit-from-audit")
	_ = writer.WriteField("modId", "ServerTools")
	_ = writer.WriteField("inventoryRevision", "rev")
	_ = writer.WriteField("confirm", "true")
	file, err := writer.CreateFormFile("package", "ue4ss.zip")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = file.Write([]byte("zip-data"))
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(
		http.MethodPost, "/api/v1/games/palworld/mods/workshop/install", bytes.NewReader(body.Bytes()),
	)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.AddCookie(cookie)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusCreated || service.installRequest.WorkshopID != "3625223587" ||
		!service.installRequest.Confirm || service.installRequest.FileName != "ue4ss.zip" ||
		service.packageContents != "zip-data" {
		t.Fatalf("install = %d %s request=%#v data=%q", response.Code, response.Body.String(), service.installRequest, service.packageContents)
	}
	if service.installRequest.Update {
		t.Fatal("install must not replace files")
	}
	update := httptest.NewRequest(http.MethodPost, "/api/v1/games/palworld/mods/workshop/update", &body)
	update.Header.Set("Content-Type", writer.FormDataContentType())
	update.AddCookie(cookie)
	result := httptest.NewRecorder()
	handler.ServeHTTP(result, update)
	if result.Code != http.StatusOK || !service.installRequest.Update || service.installRequest.ModID != "ServerTools" || service.installRequest.InventoryRevision != "rev" {
		t.Fatalf("update = %d %s", result.Code, result.Body.String())
	}
	audit := requestForTest(t, handler, http.MethodGet, "/api/v1/access/operation-audit", "", cookie)
	if audit.Code != http.StatusOK || !strings.Contains(audit.Body.String(), operationEventPalworldModInstalled) || !strings.Contains(audit.Body.String(), operationEventPalworldModUpdated) ||
		!strings.Contains(audit.Body.String(), "3625223587") || strings.Contains(audit.Body.String(), "omit-from-audit") {
		t.Fatalf("mod install audit = %d %s", audit.Code, audit.Body.String())
	}

	plan := requestForTest(
		t, handler, http.MethodPost, "/api/v1/games/palworld/mods/plan",
		`{"action":"adopt","modId":"ServerTools","inventoryRevision":"mods-revision"}`, cookie,
	)
	if plan.Code != http.StatusOK || service.planRequest.Action != mods.ActionAdopt ||
		!strings.Contains(plan.Body.String(), `"requiresStopped":false`) {
		t.Fatalf("mod plan = %d %s request=%#v", plan.Code, plan.Body.String(), service.planRequest)
	}
	unconfirmed := requestForTest(
		t, handler, http.MethodPost, "/api/v1/games/palworld/mods/apply",
		`{"action":"adopt","modId":"ServerTools","inventoryRevision":"mods-revision"}`, cookie,
	)
	if unconfirmed.Code != http.StatusBadRequest || service.applyRequest.ModID != "" {
		t.Fatalf("unconfirmed apply = %d %s request=%#v", unconfirmed.Code, unconfirmed.Body.String(), service.applyRequest)
	}
	apply := requestForTest(
		t, handler, http.MethodPost, "/api/v1/games/palworld/mods/apply",
		`{"action":"adopt","modId":"ServerTools","inventoryRevision":"mods-revision","confirm":true}`, cookie,
	)
	if apply.Code != http.StatusAccepted || !service.applyRequest.Confirm ||
		!strings.Contains(apply.Body.String(), `"activityId":"pal-mod-test"`) {
		t.Fatalf("mod apply = %d %s request=%#v", apply.Code, apply.Body.String(), service.applyRequest)
	}
	remove := requestForTest(
		t, handler, http.MethodPost, "/api/v1/games/palworld/mods/apply",
		`{"action":"remove","modId":"ServerTools","inventoryRevision":"mods-revision","startAndVerify":true,"confirm":true}`, cookie,
	)
	if remove.Code != http.StatusAccepted || service.applyRequest.Action != mods.ActionRemove || !service.applyRequest.StartAndVerify {
		t.Fatalf("mod remove = %d %s request=%#v", remove.Code, remove.Body.String(), service.applyRequest)
	}
	audit = requestForTest(t, handler, http.MethodGet, "/api/v1/access/operation-audit", "", cookie)
	if audit.Code != http.StatusOK || !strings.Contains(audit.Body.String(), operationEventPalworldModChange) ||
		!strings.Contains(audit.Body.String(), "ServerTools") || !strings.Contains(audit.Body.String(), "安全隔离移除") {
		t.Fatalf("mod change audit = %d %s", audit.Code, audit.Body.String())
	}
}

func TestSystemSettingsSaveIsStrictAndAudited(t *testing.T) {
	handler := newTestHandler(t, config.Config{AdminPassword: "correct"})
	cookie := loginTestHandler(t, handler)
	patch := panel.SystemSettingsPatch{
		Revision: "demo", InstallRoot: `C:\GameServers`, SteamCmdRoot: `C:\SteamCMD`,
		DiscoveryRoots: []string{`C:\GameServers`}, BackupRetentionDays: 30,
		BackupMaxTotalGB: 20, ShutdownWaitSeconds: 30, SteamCmdNoProgressMinutes: 30,
		PalworldPort: 8211, TrustedProxyCIDRs: []string{"127.0.0.0/8", "::1/128"},
	}
	body, err := json.Marshal(patch)
	if err != nil {
		t.Fatal(err)
	}
	response := requestForTest(t, handler, http.MethodPatch, "/api/v1/system/settings", string(body), cookie)
	if response.Code != http.StatusOK {
		t.Fatalf("settings response = %d %s", response.Code, response.Body.String())
	}
	audit := requestForTest(t, handler, http.MethodGet, "/api/v1/access/operation-audit", "", cookie)
	var document struct {
		Entries []operationAuditEntry `json:"entries"`
	}
	if err := json.Unmarshal(audit.Body.Bytes(), &document); err != nil {
		t.Fatal(err)
	}
	if len(document.Entries) != 1 || document.Entries[0].Event != operationEventSystemUpdated ||
		document.Entries[0].TargetType != operationTargetSystem {
		t.Fatalf("settings operation audit = %#v", document.Entries)
	}
}

func TestLoginRejectsWrongPassword(t *testing.T) {
	handler := newTestHandler(t, config.Config{AdminPassword: "correct"})
	request := httptest.NewRequest(http.MethodPost, "/api/v1/session", bytes.NewBufferString(`{"password":"wrong"}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", response.Code)
	}
}

func TestLoginGateLimitsFailuresAndResets(t *testing.T) {
	gate := newLoginGate()
	now := time.Now()
	for attempt := 1; attempt <= 5; attempt++ {
		decision, admission := gate.begin("ip:198.51.100.10", false, now)
		if !decision.Allowed || admission == nil {
			t.Fatalf("attempt %d was unexpectedly blocked: %#v", attempt, decision)
		}
		assessment := admission.finish(false, now)
		if assessment.Failures != attempt {
			t.Fatalf("attempt failures = %d; want %d", assessment.Failures, attempt)
		}
	}
	decision, _ := gate.begin("ip:198.51.100.10", false, now)
	if decision.Allowed || decision.RetryAfter <= 0 || decision.Severity != "warning" {
		t.Fatalf("begin() = %#v; want warning backoff", decision)
	}
	if other, admission := gate.begin("ip:198.51.100.11", false, now); !other.Allowed {
		t.Fatal("one source IP blocked a different source IP")
	} else {
		admission.cancel()
	}

	decision, admission := gate.begin("ip:198.51.100.10", false, now.Add(time.Second))
	if !decision.Allowed {
		t.Fatalf("begin() remained blocked after backoff: %#v", decision)
	}
	admission.finish(true, now.Add(time.Second))
	if reset, admission := gate.begin("ip:198.51.100.10", false, now.Add(time.Second)); !reset.Allowed {
		t.Fatal("begin() remained blocked after successful verification")
	} else {
		admission.cancel()
	}
}

func TestSessionStoreHasBoundedSize(t *testing.T) {
	store := newSessionStore()
	for index := 0; index < maxSessions+25; index++ {
		if _, err := store.create(principal{
			Role: roleMember, CredentialID: "M-BOUNDED",
		}); err != nil {
			t.Fatalf("create session %d: %v", index, err)
		}
	}
	if len(store.sessions) != maxSessions {
		t.Fatalf("session count = %d; want %d", len(store.sessions), maxSessions)
	}
}

func TestDecodeJSONRejectsTrailingAndOversizedBodies(t *testing.T) {
	for _, test := range []struct {
		name  string
		body  string
		limit int64
	}{
		{name: "trailing value", body: `{"value":"ok"} {"value":"extra"}`, limit: 1024},
		{name: "trailing junk", body: `{"value":"ok"} junk`, limit: 1024},
		{name: "oversized", body: `{"value":"` + strings.Repeat("x", 64) + `"}`, limit: 32},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(test.body))
			request.Header.Set("Content-Type", "application/json")
			var target struct {
				Value string `json:"value"`
			}
			if err := decodeJSONLimit(request, &target, test.limit); err == nil {
				t.Fatal("decodeJSONLimit() accepted an invalid request body")
			}
		})
	}
}

func TestLoginUsesSecureCookieBehindHTTPSProxy(t *testing.T) {
	handler := newTestHandler(t, config.Config{AdminPassword: "correct"})
	request := httptest.NewRequest(http.MethodPost, "/api/v1/session", bytes.NewBufferString(`{"password":"correct"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Forwarded-Proto", "https")
	request.RemoteAddr = "127.0.0.1:12345"
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)
	cookies := response.Result().Cookies()
	if cookieNamed(cookies, "hearth_session") == nil ||
		!cookieNamed(cookies, "hearth_session").Secure ||
		cookieNamed(cookies, deviceCookieName) == nil ||
		!cookieNamed(cookies, deviceCookieName).Secure {
		t.Fatalf("cookies = %#v; want a Secure session cookie", cookies)
	}
}

func TestGameActionUnsafeConfirmationBoundary(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		wantStatus int
	}{
		{
			name:       "restart accepts explicit fallback confirmation",
			body:       `{"action":"restart","allowUnsafe":true}`,
			wantStatus: http.StatusAccepted,
		},
		{
			name:       "update cannot use force fallback",
			body:       `{"action":"update","allowUnsafe":true}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "version check is an accepted read-only Steam task",
			body:       `{"action":"check-update"}`,
			wantStatus: http.StatusAccepted,
		},
		{
			name:       "version check cannot use force fallback",
			body:       `{"action":"check-update","allowUnsafe":true}`,
			wantStatus: http.StatusBadRequest,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := newTestHandler(t, config.Config{AdminPassword: "correct"})
			cookie := loginTestHandler(t, handler)
			request := httptest.NewRequest(
				http.MethodPost,
				"/api/v1/games/palworld/actions",
				bytes.NewBufferString(test.body),
			)
			request.Header.Set("Content-Type", "application/json")
			request.AddCookie(cookie)
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
			}
		})
	}
}

func loginTestHandler(t *testing.T, handler http.Handler) *http.Cookie {
	t.Helper()
	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/session",
		bytes.NewBufferString(`{"password":"correct"}`),
	)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("login status = %d body = %s", response.Code, response.Body.String())
	}
	cookies := response.Result().Cookies()
	sessionCookie := cookieNamed(cookies, "hearth_session")
	if sessionCookie == nil {
		t.Fatalf("login cookies = %#v", cookies)
	}
	return sessionCookie
}

func cookieNamed(cookies []*http.Cookie, name string) *http.Cookie {
	for _, cookie := range cookies {
		if cookie.Name == name {
			return cookie
		}
	}
	return nil
}

func newTestHandler(t *testing.T, cfg config.Config) http.Handler {
	t.Helper()
	handler, err := New(cfg, panel.NewDemoService())
	if err != nil {
		t.Fatalf("create HTTP handler: %v", err)
	}
	return handler
}

type logTestService struct {
	*panel.DemoService
	overview panel.Overview
}

func (s *logTestService) Overview() panel.Overview {
	return s.overview
}

func TestLogsAreLinkedAndLoadedOnDemand(t *testing.T) {
	directory := t.TempDir()
	panelLog := filepath.Join(directory, "hearth.log")
	if err := os.WriteFile(panelLog, []byte("panel-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	logDirectory := filepath.Join(directory, "panel-logs")
	if err := os.MkdirAll(logDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	const taskLogID = "steamcmd-update-20260802-120000.000000001.log"
	if err := os.WriteFile(filepath.Join(logDirectory, taskLogID), []byte("task-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logDirectory, "unreferenced.log"), []byte("hidden\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	service := &logTestService{
		DemoService: panel.NewDemoService(),
		overview: panel.Overview{Activities: []panel.Activity{{
			ID: "activity-1", GameID: "palworld", Action: "update",
			Title: "服务器已是最新版", Status: "success", CreatedAt: now, UpdatedAt: now,
			Logs: []panel.LogRef{{ID: taskLogID, Label: "SteamCMD 更新日志"}},
		}}},
	}
	handler, err := New(config.Config{
		AdminPassword: "correct", LogFile: panelLog,
		Games: config.GamesConfig{Palworld: config.GameConfig{InstallDir: directory}},
	}, service)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	cookie := loginTestHandler(t, handler)

	metadataRequest := httptest.NewRequest(http.MethodGet, "/api/v1/logs", nil)
	metadataRequest.AddCookie(cookie)
	metadata := httptest.NewRecorder()
	handler.ServeHTTP(metadata, metadataRequest)
	if metadata.Code != http.StatusOK {
		t.Fatalf("metadata status = %d body = %s", metadata.Code, metadata.Body.String())
	}
	if strings.Contains(metadata.Body.String(), "panel-secret") || strings.Contains(metadata.Body.String(), "task-secret") {
		t.Fatalf("metadata eagerly included log content: %s", metadata.Body.String())
	}
	if !strings.Contains(metadata.Body.String(), taskLogID) {
		t.Fatalf("metadata omitted activity log reference: %s", metadata.Body.String())
	}

	logRequest := httptest.NewRequest(http.MethodGet, "/api/v1/logs/"+taskLogID, nil)
	logRequest.AddCookie(cookie)
	logResponse := httptest.NewRecorder()
	handler.ServeHTTP(logResponse, logRequest)
	if logResponse.Code != http.StatusOK || !strings.Contains(logResponse.Body.String(), "task-secret") {
		t.Fatalf("task log status = %d body = %s", logResponse.Code, logResponse.Body.String())
	}

	unreferencedRequest := httptest.NewRequest(http.MethodGet, "/api/v1/logs/unreferenced.log", nil)
	unreferencedRequest.AddCookie(cookie)
	unreferencedResponse := httptest.NewRecorder()
	handler.ServeHTTP(unreferencedResponse, unreferencedRequest)
	if unreferencedResponse.Code != http.StatusNotFound {
		t.Fatalf("unreferenced log status = %d body = %s", unreferencedResponse.Code, unreferencedResponse.Body.String())
	}
}

func TestSecurityHeadersAllowOnlyWasmEvaluation(t *testing.T) {
	handler := securityHeaders(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	policy := response.Header().Get("Content-Security-Policy")
	if !strings.Contains(policy, "script-src 'self' 'wasm-unsafe-eval'") {
		t.Fatalf("Content-Security-Policy does not permit WebAssembly: %q", policy)
	}
	if strings.Contains(policy, "'unsafe-eval'") {
		t.Fatalf("Content-Security-Policy permits general eval: %q", policy)
	}
}

func TestSecurityHeadersCachePolicy(t *testing.T) {
	handler := securityHeaders(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	tests := []struct {
		path string
		want string
	}{
		{path: "/", want: "no-store, max-age=0"},
		{path: "/favicon.svg", want: "no-store, max-age=0"},
		{path: "/api/v1/health", want: "no-store"},
		{path: "/assets/app-abc123.js", want: "public, max-age=31536000, immutable"},
	}
	for _, test := range tests {
		request := httptest.NewRequest(http.MethodGet, test.path, nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if got := response.Header().Get("Cache-Control"); got != test.want {
			t.Errorf("%s Cache-Control = %q; want %q", test.path, got, test.want)
		}
	}
}

func TestVersionCheckUsesUpdatePermission(t *testing.T) {
	permission, ok := permissionForAction("check-update")
	if !ok {
		t.Fatal("check-update action was rejected")
	}
	if permission != permissionGameUpdate {
		t.Fatalf("permission = %q; want %q", permission, permissionGameUpdate)
	}
}

func TestMemberOverviewOnlyIncludesPermittedRunningActivities(t *testing.T) {
	identity := principal{Role: roleMember, Permissions: []string{permissionGameControl}}
	activities := []panel.Activity{
		{ID: "running-control", Action: "restart", Status: "running"},
		{ID: "completed-control", Action: "restart", Status: "success"},
		{ID: "failed-control", Action: "stop", Status: "error"},
		{ID: "running-update", Action: "update", Status: "running"},
	}

	visible := permittedActivities(identity, activities)
	if len(visible) != 1 || visible[0].ID != "running-control" {
		t.Fatalf("visible activities = %#v; want only permitted running activity", visible)
	}
}
