package palworld

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	modmodel "hearth/internal/mods"
)

const updatedModInfo = `{"PackageName":"ServerTools","Version":"2","InstallRules":[{"IsServer":true}]}`

func TestWorkshopModUpdate(t *testing.T) {
	for _, test := range []string{"enabled", "disabled", "missing dependency", "same version", "wrong package", "wrong workshop", "external", "stale", "not confirmed", "install only", "started during backup", "backup failure"} {
		t.Run(test, func(t *testing.T) {
			s, platform := newStartVerificationModService(t, 200)
			root := s.config.InstallDir
			target := filepath.Join(root, "Mods", "Workshop", "3760000001")
			if err := os.WriteFile(filepath.Join(target, "old.txt"), []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			if test != "disabled" {
				if err := os.WriteFile(filepath.Join(root, "Mods", "PalModSettings.ini"), []byte("[PalModSettings]\nbGlobalEnableMod=True\nActiveModList=ServerTools\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if test == "external" {
				if err := os.Remove(palworldManagedModsPath(root)); err != nil {
					t.Fatal(err)
				}
			}
			inv, err := s.ModInventory()
			if err != nil {
				t.Fatal(err)
			}
			req := modmodel.PackageInstallRequest{Update: true, Confirm: true, InventoryRevision: inv.Revision, ModID: "ServerTools", WorkshopID: "3760000001", FileName: "update.zip"}
			info := updatedModInfo
			switch test {
			case "missing dependency":
				info = strings.Replace(info, "{", `{"Dependencies":["Missing"],`, 1)
			case "same version":
				info = strings.Replace(info, `"2"`, `"1"`, 1)
			case "wrong package":
				info = strings.Replace(info, "ServerTools", "Other", 1)
			case "wrong workshop":
				req.WorkshopID = "3760000002"
			case "stale":
				req.InventoryRevision = "stale"
			case "not confirmed":
				req.Confirm = false
			case "install only":
				req.Update = false
			case "started during backup":
				platform.onSample = func(count int, p *fakePlatform) {
					if count == 2 {
						p.running = true
					}
				}
			case "backup failure":
				s.config.BackupDir = s.config.SettingsFile
			}
			req.Package = bytes.NewReader(modArchive(t, map[string]string{"Info.json": info, "new.txt": "new"}))
			updated, err := s.InstallWorkshopPackage(context.Background(), req)
			if test != "enabled" && test != "disabled" {
				after, scanErr := s.ModInventory()
				if err == nil || scanErr != nil || after.Revision != inv.Revision {
					t.Fatalf("rejection: %v, scan: %v, inventory: %+v", err, scanErr, after)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if updated.Mods[0].Version != "2" || updated.Mods[0].Enabled != (test == "enabled") {
				t.Fatal(updated)
			}
			if _, err := os.Stat(filepath.Join(target, "old.txt")); !os.IsNotExist(err) {
				t.Fatal("old file retained")
			}
			backups, err := filepath.Glob(filepath.Join(s.config.BackupDir, "*.zip"))
			if err != nil || len(backups) != 1 {
				t.Fatal(backups, err)
			}
			archive, err := zip.OpenReader(backups[0])
			if err != nil {
				t.Fatal(err)
			}
			defer archive.Close()
			old, err := archive.Open("Mods/Workshop/3760000001/old.txt")
			if err != nil {
				t.Fatal(err)
			}
			defer old.Close()
			data, err := io.ReadAll(old)
			if err != nil || string(data) != "old" {
				t.Fatal("old mod missing from backup")
			}
		})
	}
}

func TestWorkshopUpdateRestoresOriginalIfActivationFails(t *testing.T) {
	s, _ := newStartVerificationModService(t, 200)
	inv, err := s.ModInventory()
	if err != nil {
		t.Fatal(err)
	}
	info, err := parsePalworldModInfo([]byte(updatedModInfo))
	if err != nil {
		t.Fatal(err)
	}
	root := s.config.InstallDir
	target := filepath.Join(root, "Mods", "Workshop", "3760000001")
	if err := os.Mkdir(filepath.Join(root, "Mods", ".hearth-staging"), 0700); err != nil {
		t.Fatal(err)
	}
	_, err = s.updateWorkshopPackage(context.Background(), inv, "3760000001", info, filepath.Join(root, "missing"), target)
	if err == nil || !strings.Contains(err.Error(), "已恢复旧版") {
		t.Fatalf("rollback: %v", err)
	}
	after, err := s.ModInventory()
	if err != nil || after.Revision != inv.Revision {
		t.Fatalf("not restored: %+v %v", after, err)
	}
}
