package palworld

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	modmodel "hearth/internal/mods"
	"hearth/internal/panel"
)

func TestModDependencyFailureDoesNotQueueOrWrite(t *testing.T) {
	service, _ := newStartVerificationModService(t, http.StatusOK)
	infoPath := filepath.Join(service.config.InstallDir, "Mods", "Workshop", "3760000001", "Info.json")
	if err := os.WriteFile(infoPath, []byte(`{"PackageName":"ServerTools","InstallRules":{"IsServer":true},"Dependencies":["Missing"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	inventory, err := service.ModInventory()
	if err != nil {
		t.Fatal(err)
	}
	request := modmodel.MutationRequest{Action: modmodel.ActionEnable, ModID: "ServerTools", InventoryRevision: inventory.Revision, Confirm: true}
	if _, err := service.PlanModChange(context.Background(), request); !errors.Is(err, panel.ErrUnsafe) {
		t.Fatalf("preview error = %v", err)
	}
	if _, err := service.ApplyModChange(context.Background(), request); !errors.Is(err, panel.ErrUnsafe) {
		t.Fatalf("apply error = %v", err)
	}
	if len(service.activitySnapshot()) != 0 || service.busy {
		t.Fatal("dependency rejection queued work or retained the busy lock")
	}
	after, err := service.ModInventory()
	if err != nil {
		t.Fatal(err)
	}
	if after.Revision != inventory.Revision {
		t.Fatal("dependency rejection modified mod state")
	}
	if _, err := os.Stat(service.config.BackupDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dependency rejection created a backup: %v", err)
	}
}

func TestModDependencyProtection(t *testing.T) {
	mod := func(id string, enabled bool, dependencies ...string) modmodel.Descriptor {
		return modmodel.Descriptor{ID: id, Enabled: enabled, Dependencies: dependencies,
			Compatibility: modmodel.CompatibilitySupported, Ownership: modmodel.OwnershipExternal}
	}
	for _, test := range []struct {
		name   string
		action modmodel.Action
		mods   []modmodel.Descriptor
		want   string
	}{
		{"missing dependency", modmodel.ActionEnable, []modmodel.Descriptor{mod("Target", false, "Base")}, "缺少"},
		{"disabled dependency", modmodel.ActionEnable, []modmodel.Descriptor{mod("Target", false, "Base"), mod("Base", false)}, "尚未启用"},
		{"enabled external dependency", modmodel.ActionEnable, []modmodel.Descriptor{mod("Target", false, "base"), mod("Base", true)}, ""},
		{"transitive missing dependency", modmodel.ActionEnable, []modmodel.Descriptor{mod("Target", false, "Base"), mod("Base", true, "Core")}, "Core"},
		{"cycle", modmodel.ActionEnable, []modmodel.Descriptor{mod("Target", false, "Base"), mod("Base", true, "Target")}, "循环"},
		{"self dependency", modmodel.ActionEnable, []modmodel.Descriptor{mod("Target", false, "target")}, "循环"},
		{"disable required dependency", modmodel.ActionDisable, []modmodel.Descriptor{mod("Base", true), mod("Target", true, "base")}, "Target"},
		{"remove required dependency", modmodel.ActionRemove, []modmodel.Descriptor{mod("Base", true), mod("Target", true, "Base")}, "Target"},
		{"disabled dependent permits removal", modmodel.ActionRemove, []modmodel.Descriptor{mod("Base", true), mod("Target", false, "Base")}, ""},
		{"adoption does not activate", modmodel.ActionAdopt, []modmodel.Descriptor{mod("Target", false, "Missing")}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := validateModDependencies(modmodel.Inventory{Mods: test.mods}, test.mods[0], test.action)
			if test.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if !errors.Is(err, panel.ErrUnsafe) || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v; want unsafe error containing %q", err, test.want)
			}
		})
	}
	unknown := mod("Base", true)
	unknown.Compatibility = modmodel.CompatibilityUnknown
	target := mod("Target", false, "Base")
	if err := validateModDependencies(modmodel.Inventory{Mods: []modmodel.Descriptor{target, unknown}}, target, modmodel.ActionEnable); !errors.Is(err, panel.ErrUnsafe) {
		t.Fatalf("unknown server compatibility allowed: %v", err)
	}
}
