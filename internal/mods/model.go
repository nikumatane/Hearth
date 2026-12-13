// Package mods defines the cross-game safety contract for future mod adapters.
// It intentionally has no HTTP or filesystem executor in 1.4.0: unfinished
// Palworld and DST operations remain invisible and unreachable from the panel.
package mods

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

type Source string

const (
	SourceOfficialPackage Source = "official_package"
	SourceSteamWorkshop   Source = "steam_workshop"
	SourceExisting        Source = "existing"
)

type Ownership string

const (
	OwnershipHearth   Ownership = "hearth"
	OwnershipExternal Ownership = "external"
)

type Compatibility string

const (
	CompatibilitySupported   Compatibility = "supported"
	CompatibilityUnsupported Compatibility = "unsupported"
	CompatibilityUnknown     Compatibility = "unknown"
)

type Descriptor struct {
	ID              string        `json:"id"`
	GameID          string        `json:"gameId"`
	Name            string        `json:"name"`
	Source          Source        `json:"source"`
	SourceReference string        `json:"sourceReference"`
	Version         string        `json:"version,omitempty"`
	Enabled         bool          `json:"enabled"`
	Ownership       Ownership     `json:"ownership"`
	Compatibility   Compatibility `json:"compatibility"`
	Dependencies    []string      `json:"dependencies"`
	Warnings        []string      `json:"warnings"`
}

type Inventory struct {
	GameID    string       `json:"gameId"`
	Revision  string       `json:"revision"`
	Managed   bool         `json:"managed"`
	Mods      []Descriptor `json:"mods"`
	Warnings  []string     `json:"warnings"`
	ScannedAt time.Time    `json:"scannedAt"`
}

// WorkshopItem is the public metadata Hearth can resolve without a Steam
// account. It deliberately excludes HTML descriptions and arbitrary URLs so
// callers can render a small, stable confirmation surface.
type WorkshopItem struct {
	ID          string     `json:"id"`
	AppID       string     `json:"appId"`
	Title       string     `json:"title"`
	CreatorID   string     `json:"creatorId,omitempty"`
	FileSize    int64      `json:"fileSize"`
	UpdatedAt   *time.Time `json:"updatedAt,omitempty"`
	WorkshopURL string     `json:"workshopUrl"`
}

// PackageInstallRequest carries an administrator-confirmed official Workshop
// package. Package is streamed and must not be retained by the caller after
// InstallWorkshopPackage returns.
type PackageInstallRequest struct {
	Update            bool
	ModID             string
	InventoryRevision string
	WorkshopID        string
	FileName          string
	Package           io.Reader
	Confirm           bool
}

// ManagementService is the mutation-capable extension of the read-only mod
// inventory. Implementations must keep metadata lookup read-only and validate
// package contents before committing files.
type ManagementService interface {
	LookupWorkshopItem(context.Context, string, string) (WorkshopItem, error)
	InstallWorkshopPackage(context.Context, string, PackageInstallRequest) (Inventory, error)
	PlanModChange(context.Context, string, MutationRequest) (Plan, error)
	ApplyModChange(context.Context, string, MutationRequest) (MutationResult, error)
}

type Action string

const (
	ActionAdopt   Action = "adopt"
	ActionInstall Action = "install"
	ActionUpdate  Action = "update"
	ActionEnable  Action = "enable"
	ActionDisable Action = "disable"
	ActionRemove  Action = "remove"
)

type ChangeRequest struct {
	Action Action
	Mod    Descriptor
}

type Change struct {
	Action          Action   `json:"action"`
	ModID           string   `json:"modId"`
	FromVersion     string   `json:"fromVersion,omitempty"`
	ToVersion       string   `json:"toVersion,omitempty"`
	RequiresStopped bool     `json:"requiresStopped"`
	RequiresBackup  bool     `json:"requiresBackup"`
	Warnings        []string `json:"warnings"`
}

type Plan struct {
	GameID            string    `json:"gameId"`
	InventoryRevision string    `json:"inventoryRevision"`
	Changes           []Change  `json:"changes"`
	CreatedAt         time.Time `json:"createdAt"`
}

// MutationRequest is used for both preview and execution. ApplyModChange must
// rebuild the plan from current state and reject a stale InventoryRevision;
// callers cannot execute a client-edited Plan.
type MutationRequest struct {
	Action            Action `json:"action"`
	ModID             string `json:"modId"`
	InventoryRevision string `json:"inventoryRevision"`
	StartAndVerify    bool   `json:"startAndVerify"`
	Confirm           bool   `json:"confirm"`
}

type MutationResult struct {
	Plan       Plan   `json:"plan"`
	ActivityID string `json:"activityId"`
}

type ExecutionRecord struct {
	Plan              Plan
	SnapshotReference string
	StartedAt         time.Time
	CompletedAt       time.Time
	RolledBack        bool
	Error             string
}

// BuildPlan performs only deterministic validation. Adapters must separately
// acquire packages, verify their game-specific metadata and execute the plan.
func BuildPlan(inventory Inventory, requests []ChangeRequest, now time.Time) (Plan, error) {
	if strings.TrimSpace(inventory.GameID) == "" || strings.TrimSpace(inventory.Revision) == "" {
		return Plan{}, errors.New("mod inventory identity is incomplete")
	}
	if !inventory.Managed {
		return Plan{}, errors.New("mod changes require a managed game")
	}
	existing := make(map[string]Descriptor, len(inventory.Mods))
	for _, mod := range inventory.Mods {
		if err := validateDescriptor(mod, inventory.GameID); err != nil {
			return Plan{}, err
		}
		if _, duplicate := existing[mod.ID]; duplicate {
			return Plan{}, fmt.Errorf("duplicate mod id %q", mod.ID)
		}
		existing[mod.ID] = mod
	}
	plan := Plan{GameID: inventory.GameID, InventoryRevision: inventory.Revision, CreatedAt: now}
	seen := make(map[string]struct{}, len(requests))
	for _, request := range requests {
		key := string(request.Action) + "\x00" + request.Mod.ID
		if _, duplicate := seen[key]; duplicate {
			return Plan{}, fmt.Errorf("duplicate mod change %q", request.Mod.ID)
		}
		seen[key] = struct{}{}
		current, installed := existing[request.Mod.ID]
		change := Change{
			Action: request.Action, ModID: request.Mod.ID,
			RequiresStopped: true, RequiresBackup: true, Warnings: []string{},
		}
		switch request.Action {
		case ActionAdopt:
			if !installed {
				return Plan{}, fmt.Errorf("mod %q is not installed", request.Mod.ID)
			}
			if current.Ownership != OwnershipExternal {
				return Plan{}, fmt.Errorf("mod %q is already owned by Hearth", request.Mod.ID)
			}
			change.RequiresStopped = false
			change.RequiresBackup = false
			change.FromVersion, change.ToVersion = current.Version, current.Version
		case ActionInstall:
			if installed {
				return Plan{}, fmt.Errorf("mod %q is already installed", request.Mod.ID)
			}
			if err := validateDescriptor(request.Mod, inventory.GameID); err != nil {
				return Plan{}, err
			}
			if request.Mod.Ownership != OwnershipHearth {
				return Plan{}, errors.New("new mod installations must be owned by Hearth")
			}
			change.ToVersion = request.Mod.Version
			if len(request.Mod.Dependencies) > 0 {
				change.Warnings = append(change.Warnings, "dependencies require adapter verification")
			}
		case ActionUpdate:
			if !installed {
				return Plan{}, fmt.Errorf("mod %q is not installed", request.Mod.ID)
			}
			if current.Ownership != OwnershipHearth {
				return Plan{}, fmt.Errorf("mod %q is externally owned and cannot be updated", request.Mod.ID)
			}
			change.FromVersion, change.ToVersion = current.Version, request.Mod.Version
			if strings.TrimSpace(change.ToVersion) == "" || change.ToVersion == change.FromVersion {
				return Plan{}, fmt.Errorf("mod %q update version is unchanged or empty", request.Mod.ID)
			}
		case ActionEnable, ActionDisable:
			if !installed {
				return Plan{}, fmt.Errorf("mod %q is not installed", request.Mod.ID)
			}
			if current.Ownership != OwnershipHearth {
				return Plan{}, fmt.Errorf("mod %q must be adopted before changing enabled state", request.Mod.ID)
			}
			if request.Action == ActionEnable && current.Compatibility != CompatibilitySupported {
				return Plan{}, fmt.Errorf("mod %q does not declare dedicated-server compatibility", request.Mod.ID)
			}
			if request.Action == ActionEnable && current.Enabled {
				return Plan{}, fmt.Errorf("mod %q is already enabled", request.Mod.ID)
			}
			if request.Action == ActionDisable && !current.Enabled {
				return Plan{}, fmt.Errorf("mod %q is already disabled", request.Mod.ID)
			}
			change.FromVersion, change.ToVersion = current.Version, current.Version
		case ActionRemove:
			if !installed {
				return Plan{}, fmt.Errorf("mod %q is not installed", request.Mod.ID)
			}
			if current.Ownership != OwnershipHearth {
				return Plan{}, fmt.Errorf("mod %q is externally owned and cannot be removed", request.Mod.ID)
			}
			change.FromVersion = current.Version
		default:
			return Plan{}, fmt.Errorf("unsupported mod action %q", request.Action)
		}
		plan.Changes = append(plan.Changes, change)
	}
	return plan, nil
}

func validateDescriptor(mod Descriptor, gameID string) error {
	if strings.TrimSpace(mod.ID) == "" || strings.ContainsAny(mod.ID, "\x00\r\n/\\") {
		return errors.New("mod id is empty or unsafe")
	}
	if mod.GameID != gameID {
		return fmt.Errorf("mod %q belongs to another game", mod.ID)
	}
	if strings.TrimSpace(mod.Name) == "" || strings.TrimSpace(mod.SourceReference) == "" {
		return fmt.Errorf("mod %q metadata is incomplete", mod.ID)
	}
	switch mod.Source {
	case SourceOfficialPackage, SourceSteamWorkshop, SourceExisting:
	default:
		return fmt.Errorf("mod %q source is unsupported", mod.ID)
	}
	switch mod.Ownership {
	case OwnershipHearth, OwnershipExternal:
	default:
		return fmt.Errorf("mod %q ownership is unsupported", mod.ID)
	}
	return nil
}
