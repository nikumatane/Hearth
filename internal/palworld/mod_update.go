package palworld

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	modmodel "hearth/internal/mods"
	"hearth/internal/panel"
)

func (s *Service) updateWorkshopPackage(ctx context.Context, current modmodel.Inventory, workshopID string, info palworldModInfo, packageRoot, target string) (modmodel.Inventory, error) {
	old, err := findInventoryMod(current, info.PackageName)
	if err != nil {
		return modmodel.Inventory{}, err
	}
	if old.ID != info.PackageName || old.SourceReference != "Mods/Workshop/"+workshopID || old.Ownership != modmodel.OwnershipHearth {
		return modmodel.Inventory{}, fmt.Errorf("%w: 仅可更新已接管且 Workshop ID 和 PackageName 一致的模组", panel.ErrUnsafe)
	}
	next := old
	next.Version = info.Version
	next.Dependencies, _ = palworldModDependencies(info.Dependencies)
	next.Compatibility = modmodel.CompatibilitySupported
	if _, err := modmodel.BuildPlan(current, []modmodel.ChangeRequest{{Action: modmodel.ActionUpdate, Mod: next}}, time.Now()); err != nil {
		return modmodel.Inventory{}, fmt.Errorf("%w: 请上传版本号非空且不同的完整模组包：%v", panel.ErrUnsafe, err)
	}
	if next.Enabled {
		if err := validateModDependencies(current, next, modmodel.ActionEnable); err != nil {
			return modmodel.Inventory{}, err
		}
	}
	if pathWithinModRoot(target, s.config.BackupDir) {
		return modmodel.Inventory{}, fmt.Errorf("%w: 备份目录不能位于待更新模组内", panel.ErrUnsafe)
	}
	if _, err := s.createBackupWithMod(workshopID); err != nil {
		return modmodel.Inventory{}, fmt.Errorf("更新前备份失败：%w", err)
	}
	latest, err := s.ModInventory()
	if err != nil {
		return modmodel.Inventory{}, err
	}
	if latest.Revision != current.Revision {
		return modmodel.Inventory{}, fmt.Errorf("%w: 模组清单已变化，已取消更新", panel.ErrUnsafe)
	}
	process, _, err := s.platform.sample(s.config.ProcessName, s.config.InstallDir)
	if err != nil {
		return modmodel.Inventory{}, err
	}
	if process.Running {
		return modmodel.Inventory{}, fmt.Errorf("%w: Palworld 已启动，已取消更新", panel.ErrUnsafe)
	}
	if err := ctx.Err(); err != nil {
		return modmodel.Inventory{}, err
	}

	// Keep the original outside the upload's unconditional cleanup until verified.
	rollbackDir, err := os.MkdirTemp(filepath.Join(s.config.InstallDir, "Mods", ".hearth-staging"), "rollback-"+workshopID+"-")
	if err != nil {
		return modmodel.Inventory{}, err
	}
	defer os.Remove(rollbackDir) // only if empty
	original := filepath.Join(rollbackDir, "original")
	if err := os.Rename(target, original); err != nil {
		return modmodel.Inventory{}, err
	}
	restore := func(cause error) (modmodel.Inventory, error) {
		if err := os.Rename(original, target); err != nil {
			return modmodel.Inventory{}, fmt.Errorf("%v；恢复失败，原目录保留在 %s：%w", cause, original, err)
		}
		return modmodel.Inventory{}, fmt.Errorf("已恢复旧版：%w", cause)
	}
	if err := os.Rename(packageRoot, target); err != nil {
		return restore(err)
	}
	updated, err := s.ModInventory()
	if err == nil {
		verified, findErr := findInventoryMod(updated, old.ID)
		if findErr == nil && verified.SourceReference == old.SourceReference && verified.Version == next.Version && verified.Enabled == old.Enabled && verified.Ownership == old.Ownership {
			if err := os.RemoveAll(original); err != nil {
				slog.Warn("clean previous mod after backup", "path", original, "error", err)
			}
			return updated, nil
		}
		err = fmt.Errorf("%w: 更新后模组清单校验失败", panel.ErrUnsafe)
	}
	if moveErr := os.Rename(target, packageRoot); moveErr != nil {
		return modmodel.Inventory{}, fmt.Errorf("%v；无法移出新包，原目录保留在 %s：%w", err, original, moveErr)
	}
	return restore(err)
}
