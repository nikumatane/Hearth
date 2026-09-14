package palworld

import (
	"archive/zip"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"hearth/internal/config"
	modmodel "hearth/internal/mods"
	"hearth/internal/panel"
)

func TestMutatePalModSettingsPreservesUnknownContent(t *testing.T) {
	root := filepath.Join(`C:\PalServer`, "Mods", "Workshop")
	original := []byte("\xef\xbb\xbf; header\r\n[Other]\r\nKeep=Value\r\n\r\n[PalModSettings]\r\n; keep this comment\r\nbGlobalEnableMod = False\r\nActiveModList=ExternalPackage\r\nUnknownKey=keep\r\n")
	enabled, err := mutatePalModSettings(original, "ServerTools", true, root)
	if err != nil {
		t.Fatal(err)
	}
	text := string(enabled)
	for _, expected := range []string{
		"\xef\xbb\xbf; header", "[Other]", "Keep=Value", "; keep this comment",
		"bGlobalEnableMod =True", "ActiveModList=ExternalPackage", "UnknownKey=keep",
		"WorkshopRootDir=" + root, "ActiveModList=ServerTools",
	} {
		if !strings.Contains(text, expected) {
			t.Fatalf("enabled settings missing %q:\n%s", expected, text)
		}
	}
	if strings.Contains(strings.ReplaceAll(text, "\r\n", ""), "\n") {
		t.Fatalf("CRLF style was not preserved: %q", text)
	}

	disabled, err := mutatePalModSettings(enabled, "ServerTools", false, root)
	if err != nil {
		t.Fatal(err)
	}
	disabledText := string(disabled)
	if strings.Contains(disabledText, "ActiveModList=ServerTools") ||
		!strings.Contains(disabledText, "ActiveModList=ExternalPackage") ||
		!strings.Contains(disabledText, "UnknownKey=keep") {
		t.Fatalf("disabled settings = %s", disabledText)
	}
}

func TestMutatePalModSettingsRejectsExternalRootAndDuplicateKeys(t *testing.T) {
	_, err := mutatePalModSettings(
		[]byte("[PalModSettings]\nWorkshopRootDir=C:\\External\n"),
		"ServerTools", true, `C:\PalServer\Mods\Workshop`,
	)
	if !errors.Is(err, panel.ErrUnsafe) || !strings.Contains(err.Error(), "外部目录") {
		t.Fatalf("external root error = %v", err)
	}
	_, err = mutatePalModSettings(
		[]byte("[PalModSettings]\nbGlobalEnableMod=True\nbGlobalEnableMod=False\n"),
		"ServerTools", true, `C:\PalServer\Mods\Workshop`,
	)
	if !errors.Is(err, panel.ErrUnsafe) || !strings.Contains(err.Error(), "重复") {
		t.Fatalf("duplicate key error = %v", err)
	}
}

func TestApplyModChangeAdoptsEnablesAndDisablesWithBackup(t *testing.T) {
	root := t.TempDir()
	settingsFile := filepath.Join(root, "Pal", "Saved", "Config", "WindowsServer", "PalWorldSettings.ini")
	for path, contents := range map[string]string{
		settingsFile: "[/Script/Pal.PalGameWorldSettings]\nOptionSettings=(ServerName=Test)\n",
		filepath.Join(root, "Pal", "Saved", "SaveGames", "0", "world.sav"): "save",
		filepath.Join(root, "Mods", "Workshop", "3760000001", "Info.json"): `{"PackageName":"ServerTools","DisplayName":"Server Tools","Version":"1","InstallRules":[{"IsServer":true}]}`,
		filepath.Join(root, "Mods", "PalModSettings.ini"):                  "[PalModSettings]\n; preserved\nbGlobalEnableMod=False\nActiveModList=ExternalPackage\nUnknownKey=keep\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	service := &Service{
		config: config.GameConfig{
			InstallDir: root, ProcessName: "PalServer.exe", SettingsFile: settingsFile,
			BackupDir: filepath.Join(root, "backups"), BackupRetentionDays: 30, BackupMaxTotalGB: 20,
		},
		platform: &fakePlatform{},
	}

	inventory, err := service.ModInventory()
	if err != nil {
		t.Fatal(err)
	}
	adopt, err := service.ApplyModChange(context.Background(), modmodel.MutationRequest{
		Action: modmodel.ActionAdopt, ModID: "ServerTools", InventoryRevision: inventory.Revision, Confirm: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if completed := waitForActivity(t, service, adopt.ActivityID); completed.Status != "success" {
		t.Fatalf("adopt activity = %#v", completed)
	}
	adoptedInventory, err := service.ModInventory()
	if err != nil {
		t.Fatal(err)
	}
	if len(adoptedInventory.Mods) != 1 || adoptedInventory.Mods[0].Ownership != modmodel.OwnershipHearth {
		t.Fatalf("adopted inventory = %#v", adoptedInventory)
	}

	enable, err := service.ApplyModChange(context.Background(), modmodel.MutationRequest{
		Action: modmodel.ActionEnable, ModID: "ServerTools", InventoryRevision: adoptedInventory.Revision, Confirm: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if completed := waitForActivity(t, service, enable.ActivityID); completed.Status != "success" || !strings.Contains(completed.Detail, "备份") {
		t.Fatalf("enable activity = %#v", completed)
	}
	enabledInventory, err := service.ModInventory()
	if err != nil {
		t.Fatal(err)
	}
	if !enabledInventory.Mods[0].Enabled {
		t.Fatalf("enabled inventory = %#v", enabledInventory)
	}
	settings, err := os.ReadFile(filepath.Join(root, "Mods", "PalModSettings.ini"))
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"; preserved", "UnknownKey=keep", "ActiveModList=ExternalPackage", "ActiveModList=ServerTools"} {
		if !strings.Contains(string(settings), expected) {
			t.Fatalf("enabled settings missing %q: %s", expected, settings)
		}
	}
	assertLatestModBackupEntries(t, filepath.Join(root, "backups"))

	disable, err := service.ApplyModChange(context.Background(), modmodel.MutationRequest{
		Action: modmodel.ActionDisable, ModID: "ServerTools", InventoryRevision: enabledInventory.Revision, Confirm: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if completed := waitForActivity(t, service, disable.ActivityID); completed.Status != "success" {
		t.Fatalf("disable activity = %#v", completed)
	}
	disabledInventory, err := service.ModInventory()
	if err != nil {
		t.Fatal(err)
	}
	if disabledInventory.Mods[0].Enabled {
		t.Fatalf("disabled inventory = %#v", disabledInventory)
	}
	settings, err = os.ReadFile(filepath.Join(root, "Mods", "PalModSettings.ini"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(settings), "ActiveModList=ServerTools") || !strings.Contains(string(settings), "ActiveModList=ExternalPackage") {
		t.Fatalf("disabled settings = %s", settings)
	}

	remove, err := service.ApplyModChange(context.Background(), modmodel.MutationRequest{
		Action: modmodel.ActionRemove, ModID: "ServerTools", InventoryRevision: disabledInventory.Revision, Confirm: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if completed := waitForActivity(t, service, remove.ActivityID); completed.Status != "success" ||
		!strings.Contains(completed.Detail, "Mods/.hearth-removed/3760000001") {
		t.Fatalf("remove activity = %#v", completed)
	}
	removedInventory, err := service.ModInventory()
	if err != nil {
		t.Fatal(err)
	}
	if len(removedInventory.Mods) != 0 {
		t.Fatalf("removed inventory = %#v", removedInventory)
	}
	if _, err := os.Stat(filepath.Join(root, "Mods", "Workshop", "3760000001")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source directory still exists: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "Mods", ".hearth-removed", "3760000001", "Info.json")); err != nil {
		t.Fatalf("quarantined Info.json = %v", err)
	}
	managed, _, warning := readPalworldManagedMods(root)
	if warning != "" || len(managed) != 0 {
		t.Fatalf("managed after removal = %#v warning=%q", managed, warning)
	}
}

func TestApplyModChangeRejectsStaleRevisionAndRunningServer(t *testing.T) {
	root := t.TempDir()
	infoPath := filepath.Join(root, "Mods", "Workshop", "3760000001", "Info.json")
	if err := os.MkdirAll(filepath.Dir(infoPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(infoPath, []byte(`{"PackageName":"ServerTools","InstallRules":{"IsServer":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writePalworldManagedMods(root, map[string]palworldManagedMod{
		"3760000001": {PackageName: "ServerTools", InstalledAt: time.Now().UTC()},
	}); err != nil {
		t.Fatal(err)
	}
	platform := &fakePlatform{running: true, pid: 42, startedAt: time.Now().Add(-time.Minute)}
	service := &Service{config: config.GameConfig{InstallDir: root, ProcessName: "PalServer.exe"}, platform: platform}
	inventory, err := service.ModInventory()
	if err != nil {
		t.Fatal(err)
	}
	request := modmodel.MutationRequest{
		Action: modmodel.ActionEnable, ModID: "ServerTools", InventoryRevision: "stale", Confirm: true,
	}
	if _, err := service.ApplyModChange(context.Background(), request); !errors.Is(err, panel.ErrUnsafe) || !strings.Contains(err.Error(), "重新扫描") {
		t.Fatalf("stale revision error = %v", err)
	}
	request.InventoryRevision = inventory.Revision
	if _, err := service.ApplyModChange(context.Background(), request); !errors.Is(err, panel.ErrUnsafe) || !strings.Contains(err.Error(), "先停止") {
		t.Fatalf("running server error = %v", err)
	}
}

func TestAsyncModStartVerificationSuccessAndRollback(t *testing.T) {
	for _, test := range []struct {
		name            string
		restStatus      int
		invalidSettings bool
		wantStatus      string
		wantRun         bool
	}{
		{name: "healthy", restStatus: http.StatusOK, wantStatus: "success", wantRun: true},
		{name: "unhealthy rolls back", restStatus: http.StatusServiceUnavailable, wantStatus: "error", wantRun: false},
		{name: "invalid health settings roll back", invalidSettings: true, wantStatus: "error", wantRun: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, platform := newStartVerificationModService(t, test.restStatus)
			if test.invalidSettings {
				if err := os.WriteFile(service.config.SettingsFile, []byte("invalid"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			inventory, err := service.ModInventory()
			if err != nil {
				t.Fatal(err)
			}
			submission, err := service.ApplyModChange(context.Background(), modmodel.MutationRequest{
				Action: modmodel.ActionEnable, ModID: "ServerTools", InventoryRevision: inventory.Revision,
				StartAndVerify: true, Confirm: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			completed := waitForActivity(t, service, submission.ActivityID)
			if completed.Status != test.wantStatus {
				t.Fatalf("activity = %#v", completed)
			}
			process, _, err := platform.sample("PalServer.exe", service.config.InstallDir)
			if err != nil {
				t.Fatal(err)
			}
			if process.Running != test.wantRun {
				t.Fatalf("process running = %v; want %v", process.Running, test.wantRun)
			}
			updated, err := service.ModInventory()
			if err != nil {
				t.Fatal(err)
			}
			if updated.Mods[0].Enabled != test.wantRun {
				t.Fatalf("inventory after verification = %#v", updated)
			}
			if !test.wantRun {
				if !strings.Contains(completed.Detail, "原模组状态已恢复") || len(platform.terminatedPIDs()) != 1 {
					t.Fatalf("rollback activity=%#v terminated=%#v", completed, platform.terminatedPIDs())
				}
			}
		})
	}
}

func TestRemoveStartVerificationFailureRestoresDirectoryManifestAndSettings(t *testing.T) {
	service, platform := newStartVerificationModService(t, http.StatusServiceUnavailable)
	inventory, err := service.ModInventory()
	if err != nil {
		t.Fatal(err)
	}
	enable, err := service.ApplyModChange(context.Background(), modmodel.MutationRequest{
		Action: modmodel.ActionEnable, ModID: "ServerTools", InventoryRevision: inventory.Revision, Confirm: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if activity := waitForActivity(t, service, enable.ActivityID); activity.Status != "success" {
		t.Fatalf("enable activity = %#v", activity)
	}
	enabled, err := service.ModInventory()
	if err != nil {
		t.Fatal(err)
	}
	remove, err := service.ApplyModChange(context.Background(), modmodel.MutationRequest{
		Action: modmodel.ActionRemove, ModID: "ServerTools", InventoryRevision: enabled.Revision,
		StartAndVerify: true, Confirm: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	completed := waitForActivity(t, service, remove.ActivityID)
	if completed.Status != "error" || !strings.Contains(completed.Detail, "原模组状态已恢复") {
		t.Fatalf("remove rollback activity = %#v", completed)
	}
	if len(platform.terminatedPIDs()) != 1 {
		t.Fatalf("terminated = %#v", platform.terminatedPIDs())
	}
	restored, err := service.ModInventory()
	if err != nil {
		t.Fatal(err)
	}
	if len(restored.Mods) != 1 || !restored.Mods[0].Enabled || restored.Mods[0].Ownership != modmodel.OwnershipHearth {
		t.Fatalf("restored inventory = %#v", restored)
	}
	if _, err := os.Stat(filepath.Join(service.config.InstallDir, "Mods", "Workshop", "3760000001", "Info.json")); err != nil {
		t.Fatalf("restored package = %v", err)
	}
	if _, err := os.Stat(palworldRemovedModPath(service.config.InstallDir, "3760000001")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("quarantine remained after rollback: %v", err)
	}
}

func TestRemoveRefusesExistingQuarantineWithoutChangingSource(t *testing.T) {
	service, _ := newStartVerificationModService(t, http.StatusOK)
	quarantine := palworldRemovedModPath(service.config.InstallDir, "3760000001")
	if err := os.MkdirAll(quarantine, 0o700); err != nil {
		t.Fatal(err)
	}
	inventory, err := service.ModInventory()
	if err != nil {
		t.Fatal(err)
	}
	remove, err := service.ApplyModChange(context.Background(), modmodel.MutationRequest{
		Action: modmodel.ActionRemove, ModID: "ServerTools", InventoryRevision: inventory.Revision, Confirm: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	completed := waitForActivity(t, service, remove.ActivityID)
	if completed.Status != "error" || !strings.Contains(completed.Detail, "已存在隔离副本") {
		t.Fatalf("remove activity = %#v", completed)
	}
	if _, err := os.Stat(filepath.Join(service.config.InstallDir, "Mods", "Workshop", "3760000001", "Info.json")); err != nil {
		t.Fatalf("source was changed: %v", err)
	}
	if _, err := os.Stat(service.config.BackupDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preflight failure should not create a backup: %v", err)
	}
}

func TestRemoveClearsListedPackageWhenGlobalLoadingIsDisabled(t *testing.T) {
	service, _ := newStartVerificationModService(t, http.StatusOK)
	settingsPath := filepath.Join(service.config.InstallDir, "Mods", "PalModSettings.ini")
	if err := os.WriteFile(settingsPath, []byte("[PalModSettings]\nbGlobalEnableMod=False\nActiveModList=ServerTools\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	inventory, err := service.ModInventory()
	if err != nil {
		t.Fatal(err)
	}
	if inventory.Mods[0].Enabled {
		t.Fatalf("global-disabled mod reported enabled: %#v", inventory.Mods[0])
	}
	remove, err := service.ApplyModChange(context.Background(), modmodel.MutationRequest{
		Action: modmodel.ActionRemove, ModID: "ServerTools", InventoryRevision: inventory.Revision, Confirm: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if completed := waitForActivity(t, service, remove.ActivityID); completed.Status != "success" {
		t.Fatalf("remove activity = %#v", completed)
	}
	settings, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(settings), "ActiveModList=ServerTools") {
		t.Fatalf("inactive listed package was retained: %s", settings)
	}
}

func TestRemoveRejectsSymlinkedQuarantineRootBeforeBackup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks requires additional Windows privileges")
	}
	service, _ := newStartVerificationModService(t, http.StatusOK)
	external := t.TempDir()
	quarantineRoot := filepath.Dir(palworldRemovedModPath(service.config.InstallDir, "3760000001"))
	if err := os.Symlink(external, quarantineRoot); err != nil {
		t.Fatal(err)
	}
	inventory, err := service.ModInventory()
	if err != nil {
		t.Fatal(err)
	}
	remove, err := service.ApplyModChange(context.Background(), modmodel.MutationRequest{
		Action: modmodel.ActionRemove, ModID: "ServerTools", InventoryRevision: inventory.Revision, Confirm: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	completed := waitForActivity(t, service, remove.ActivityID)
	if completed.Status != "error" || !strings.Contains(completed.Detail, "隔离路径不是普通目录") {
		t.Fatalf("remove activity = %#v", completed)
	}
	if _, err := os.Stat(service.config.BackupDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unsafe quarantine should fail before backup: %v", err)
	}
}

func TestAsyncModChangeCancelsWriteIfServerStartsDuringBackup(t *testing.T) {
	service, platform := newStartVerificationModService(t, http.StatusOK)
	platform.onSample = func(sample int, platform *fakePlatform) {
		if sample == 3 {
			platform.running = true
			platform.pid = 91
			platform.startedAt = time.Now()
		}
	}
	inventory, err := service.ModInventory()
	if err != nil {
		t.Fatal(err)
	}
	submission, err := service.ApplyModChange(context.Background(), modmodel.MutationRequest{
		Action: modmodel.ActionEnable, ModID: "ServerTools", InventoryRevision: inventory.Revision, Confirm: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	completed := waitForActivity(t, service, submission.ActivityID)
	if completed.Status != "error" || !strings.Contains(completed.Detail, "备份期间检测到") {
		t.Fatalf("activity = %#v", completed)
	}
	settings, err := os.ReadFile(filepath.Join(service.config.InstallDir, "Mods", "PalModSettings.ini"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(settings), "ActiveModList=ServerTools") {
		t.Fatalf("settings changed while server started: %s", settings)
	}
}

func TestModTaskRechecksInventoryRevisionAtExecution(t *testing.T) {
	service, _ := newStartVerificationModService(t, http.StatusOK)
	inventory, err := service.ModInventory()
	if err != nil {
		t.Fatal(err)
	}
	mod := inventory.Mods[0]
	infoPath := filepath.Join(service.config.InstallDir, "Mods", "Workshop", "3760000001", "Info.json")
	if err := os.WriteFile(infoPath, []byte(`{"PackageName":"ServerTools","DisplayName":"Changed","Version":"2","InstallRules":[{"IsServer":true}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	service.busy = true
	service.activities = []panel.Activity{{
		ID: "pal-mod-revision-test", GameID: palworldID, Action: "mod_enable", Title: "test",
		Status: "running", Progress: 5, CreatedAt: now, UpdatedAt: now,
	}}
	service.performModChange("pal-mod-revision-test", modmodel.MutationRequest{
		Action: modmodel.ActionEnable, ModID: mod.ID, InventoryRevision: inventory.Revision,
	}, mod)
	completed := service.activitySnapshot()[0]
	if completed.Status != "error" || !strings.Contains(completed.Detail, "任务执行前已变化") {
		t.Fatalf("activity = %#v", completed)
	}
	settings, err := os.ReadFile(filepath.Join(service.config.InstallDir, "Mods", "PalModSettings.ini"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(settings), "ActiveModList=ServerTools") {
		t.Fatalf("settings changed after stale inventory: %s", settings)
	}
}

func newStartVerificationModService(t *testing.T, restStatus int) (*Service, *fakePlatform) {
	t.Helper()
	root := t.TempDir()
	settingsFile := filepath.Join(root, "Pal", "Saved", "Config", "WindowsServer", "PalWorldSettings.ini")
	for path, contents := range map[string]string{
		settingsFile: "[/Script/Pal.PalGameWorldSettings]\nOptionSettings=(RESTAPIEnabled=True,AdminPassword=\"admin\",ServerName=\"Test\")\n",
		filepath.Join(root, "Pal", "Saved", "SaveGames", "0", "world.sav"): "save",
		filepath.Join(root, "Mods", "Workshop", "3760000001", "Info.json"): `{"PackageName":"ServerTools","DisplayName":"Server Tools","Version":"1","InstallRules":[{"IsServer":true}]}`,
		filepath.Join(root, "Mods", "PalModSettings.ini"):                  "[PalModSettings]\nbGlobalEnableMod=False\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := writePalworldManagedMods(root, map[string]palworldManagedMod{
		"3760000001": {PackageName: "ServerTools", InstalledAt: time.Now().UTC()},
	}); err != nil {
		t.Fatal(err)
	}
	client, err := newRESTClient("http://127.0.0.1:8212", "admin", func() (string, error) { return "test-password", nil })
	if err != nil {
		t.Fatal(err)
	}
	client.client.Transport = roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		if restStatus == http.StatusOK {
			return jsonResponse(serverInfo{Version: "1.0"}), nil
		}
		return testResponse(restStatus, ""), nil
	})
	platform := &fakePlatform{}
	return &Service{
		config: config.GameConfig{
			InstallDir: root, Executable: filepath.Join(root, "PalServer.exe"), ProcessName: "PalServer.exe",
			SettingsFile: settingsFile, BackupDir: filepath.Join(root, "backups"),
			BackupRetentionDays: 30, BackupMaxTotalGB: 20,
		},
		platform: platform, rest: client, modVerificationTimeout: 50 * time.Millisecond,
	}, platform
}

func assertModBackupEntries(t *testing.T, path string) {
	t.Helper()
	archive, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	found := map[string]bool{}
	for _, file := range archive.File {
		found[file.Name] = true
	}
	for _, expected := range []string{"PalWorldSettings.ini", "Mods/PalModSettings.ini", "Mods/HearthManagedMods.json"} {
		if !found[expected] {
			t.Fatalf("backup %s missing %s; entries=%#v", path, expected, found)
		}
	}
}

func assertLatestModBackupEntries(t *testing.T, directory string) {
	t.Helper()
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("no mod backup was created")
	}
	assertModBackupEntries(t, filepath.Join(directory, entries[len(entries)-1].Name()))
}
