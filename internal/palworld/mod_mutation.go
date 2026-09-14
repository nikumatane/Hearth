package palworld

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	modmodel "hearth/internal/mods"
	"hearth/internal/panel"
)

var errPalModActiveEntryMissing = errors.New("PalModSettings.ini 中未找到该模组启用项")

func (s *Service) PlanModChange(_ context.Context, request modmodel.MutationRequest) (modmodel.Plan, error) {
	inventory, err := s.ModInventory()
	if err != nil {
		return modmodel.Plan{}, err
	}
	return buildPalworldModPlan(inventory, request, time.Now())
}

func (s *Service) ApplyModChange(_ context.Context, request modmodel.MutationRequest) (modmodel.MutationResult, error) {
	if !request.Confirm {
		return modmodel.MutationResult{}, fmt.Errorf("%w: 模组变更需要管理员明确确认", panel.ErrInvalid)
	}
	s.mu.Lock()
	if s.busy {
		s.mu.Unlock()
		return modmodel.MutationResult{}, panel.ErrBusy
	}
	s.busy = true
	s.currentAction = "mod_" + string(request.Action)
	s.mu.Unlock()
	queued := false
	defer func() {
		if queued {
			return
		}
		s.mu.Lock()
		s.busy = false
		s.currentAction = ""
		s.mu.Unlock()
	}()

	inventory, err := s.ModInventory()
	if err != nil {
		return modmodel.MutationResult{}, err
	}
	plan, err := buildPalworldModPlan(inventory, request, time.Now())
	if err != nil {
		return modmodel.MutationResult{}, err
	}
	mod, err := findInventoryMod(inventory, request.ModID)
	if err != nil {
		return modmodel.MutationResult{}, err
	}

	if request.Action == modmodel.ActionEnable || request.Action == modmodel.ActionDisable || request.Action == modmodel.ActionRemove {
		process, _, err := s.platform.sample(s.config.ProcessName, s.config.InstallDir)
		if err != nil {
			return modmodel.MutationResult{}, err
		}
		if process.Running {
			return modmodel.MutationResult{}, fmt.Errorf("%w: 修改模组启用状态前请先停止 Palworld 服务器", panel.ErrUnsafe)
		}
	}
	now := time.Now()
	activity := panel.Activity{
		ID: fmt.Sprintf("pal-mod-%d", now.UnixNano()), GameID: palworldID,
		Action: "mod_" + string(request.Action), Title: modTaskTitle(request.Action),
		Detail: "模组变更已进入串行任务队列", Status: "running", Stage: "排队", Progress: 5,
		CreatedAt: now, UpdatedAt: now,
	}
	s.mu.Lock()
	s.activities = append([]panel.Activity{activity}, s.activities...)
	if len(s.activities) > 20 {
		s.activities = s.activities[:20]
	}
	s.mu.Unlock()
	queued = true
	go s.performModChange(activity.ID, request, mod)
	return modmodel.MutationResult{Plan: plan, ActivityID: activity.ID}, nil
}

func buildPalworldModPlan(inventory modmodel.Inventory, request modmodel.MutationRequest, now time.Time) (modmodel.Plan, error) {
	if strings.TrimSpace(request.InventoryRevision) == "" {
		return modmodel.Plan{}, fmt.Errorf("%w: 缺少模组清单修订号，请重新扫描", panel.ErrInvalid)
	}
	if request.InventoryRevision != inventory.Revision {
		return modmodel.Plan{}, fmt.Errorf("%w: 模组清单已变化，请重新扫描后再操作", panel.ErrUnsafe)
	}
	if request.Action != modmodel.ActionAdopt && request.Action != modmodel.ActionEnable &&
		request.Action != modmodel.ActionDisable && request.Action != modmodel.ActionRemove {
		return modmodel.Plan{}, fmt.Errorf("%w: 当前版本不支持该模组操作", panel.ErrInvalid)
	}
	if request.Action == modmodel.ActionAdopt && request.StartAndVerify {
		return modmodel.Plan{}, fmt.Errorf("%w: 接管目录不会启动服务器", panel.ErrInvalid)
	}
	mod, err := findInventoryMod(inventory, request.ModID)
	if err != nil {
		return modmodel.Plan{}, err
	}
	if _, err := workshopIDFromDescriptor(mod); err != nil {
		return modmodel.Plan{}, err
	}
	plan, err := modmodel.BuildPlan(inventory, []modmodel.ChangeRequest{{Action: request.Action, Mod: mod}}, now)
	if err != nil {
		return modmodel.Plan{}, fmt.Errorf("%w: %v", panel.ErrUnsafe, err)
	}
	change := &plan.Changes[0]
	if err := validateModDependencies(inventory, mod, request.Action); err != nil {
		return modmodel.Plan{}, err
	}
	switch request.Action {
	case modmodel.ActionAdopt:
		change.Warnings = append(change.Warnings, "只记录 Hearth 所有权；不会移动、覆盖或删除现有模组文件")
	case modmodel.ActionEnable:
		change.Warnings = append(change.Warnings, "将启用全局官方模组加载，并在 ActiveModList 中加入该 PackageName")
		appendDependencyPlanWarnings(change, inventory, mod)
	case modmodel.ActionDisable:
		change.Warnings = append(change.Warnings, "只移除该 PackageName；其他启用项、未知键和注释保持不变")
	case modmodel.ActionRemove:
		change.Warnings = append(change.Warnings,
			"不会永久删除文件；模组目录将原子移动到 Mods/.hearth-removed/"+workshopIDForPlan(mod),
			"同一 Workshop ID 的隔离副本未人工恢复或清理前不能重新安装",
		)
	}
	if request.StartAndVerify {
		change.Warnings = append(change.Warnings, "应用后将启动 Palworld 并执行健康检查；失败时停止本任务启动的进程并恢复原模组状态")
	}
	return plan, nil
}

func (s *Service) performModChange(activityID string, request modmodel.MutationRequest, mod modmodel.Descriptor) {
	report := func(stage string, progress int, detail string) {
		s.updateActivity(activityID, stage, progress, detail)
	}
	registerLog := func(id, label string) {
		s.addActivityLog(activityID, panel.LogRef{ID: id, Label: label})
	}
	var (
		snapshot string
		taskErr  error
	)
	defer func() {
		if recovered := recover(); recovered != nil {
			taskErr = fmt.Errorf("模组任务执行发生内部错误：%v", recovered)
		}
		s.finishModActivity(activityID, request, mod, filepath.Base(snapshot), taskErr)
	}()
	current, scanErr := s.ModInventory()
	if scanErr != nil {
		taskErr = scanErr
		return
	}
	if current.Revision != request.InventoryRevision {
		taskErr = fmt.Errorf("%w: 模组清单在任务执行前已变化，未写入任何配置", panel.ErrUnsafe)
		return
	}
	mod, taskErr = findInventoryMod(current, request.ModID)
	if taskErr != nil {
		return
	}
	if taskErr = validateModDependencies(current, mod, request.Action); taskErr != nil {
		return
	}
	workshopID, workshopErr := workshopIDFromDescriptor(mod)
	if workshopErr != nil {
		taskErr = workshopErr
		return
	}
	switch request.Action {
	case modmodel.ActionAdopt:
		report("记录所有权", 45, "正在将现有 Workshop 目录加入 Hearth 管理清单")
		_, taskErr = s.adoptExistingMod(workshopID, mod)
	case modmodel.ActionEnable, modmodel.ActionDisable:
		_, snapshot, taskErr = s.changeModEnabled(
			mod, request.Action == modmodel.ActionEnable, request.StartAndVerify, report, registerLog,
		)
	case modmodel.ActionRemove:
		_, snapshot, taskErr = s.removeMod(mod, workshopID, request.StartAndVerify, report, registerLog)
	default:
		taskErr = fmt.Errorf("%w: 当前版本不支持该模组操作", panel.ErrInvalid)
	}
}

func (s *Service) finishModActivity(
	activityID string,
	request modmodel.MutationRequest,
	mod modmodel.Descriptor,
	snapshot string,
	taskErr error,
) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.busy = false
	s.currentAction = ""
	for index := range s.activities {
		if s.activities[index].ID != activityID {
			continue
		}
		activity := &s.activities[index]
		activity.UpdatedAt = time.Now()
		if taskErr != nil {
			activity.Status = "error"
			activity.Stage = "失败"
			activity.Title = modTaskFailureTitle(request.Action)
			activity.Detail = taskErr.Error()
			slog.Error("palworld mod task failed", "activity", activityID, "action", request.Action, "error", taskErr)
			return
		}
		activity.Status = "success"
		activity.Stage = "完成"
		activity.Progress = 100
		activity.Title = modTaskSuccessTitle(request.Action)
		detail := mod.Name + " 已" + modActionChinese(request.Action)
		if snapshot != "" {
			detail += "；变更前备份 " + snapshot
		}
		if request.Action == modmodel.ActionRemove {
			if workshopID, err := workshopIDFromDescriptor(mod); err == nil {
				detail += "；隔离目录 Mods/.hearth-removed/" + workshopID
			}
		}
		if request.StartAndVerify {
			detail += "；游戏进程与健康检查已通过"
		} else if request.Action != modmodel.ActionAdopt {
			detail += "；服务器保持停止"
		}
		activity.Detail = detail
		return
	}
}

func modTaskTitle(action modmodel.Action) string {
	return map[modmodel.Action]string{
		modmodel.ActionAdopt: "正在接管 Palworld 模组", modmodel.ActionEnable: "正在启用 Palworld 模组",
		modmodel.ActionDisable: "正在停用 Palworld 模组", modmodel.ActionRemove: "正在安全移除 Palworld 模组",
	}[action]
}

func modTaskSuccessTitle(action modmodel.Action) string {
	return map[modmodel.Action]string{
		modmodel.ActionAdopt: "Palworld 模组接管完成", modmodel.ActionEnable: "Palworld 模组启用完成",
		modmodel.ActionDisable: "Palworld 模组停用完成", modmodel.ActionRemove: "Palworld 模组已安全隔离",
	}[action]
}

func modTaskFailureTitle(action modmodel.Action) string {
	return map[modmodel.Action]string{
		modmodel.ActionAdopt: "Palworld 模组接管失败", modmodel.ActionEnable: "Palworld 模组启用失败",
		modmodel.ActionDisable: "Palworld 模组停用失败", modmodel.ActionRemove: "Palworld 模组安全移除失败",
	}[action]
}

func modActionChinese(action modmodel.Action) string {
	return map[modmodel.Action]string{
		modmodel.ActionAdopt: "接管", modmodel.ActionEnable: "启用", modmodel.ActionDisable: "停用",
		modmodel.ActionRemove: "安全隔离移除",
	}[action]
}

func workshopIDForPlan(mod modmodel.Descriptor) string {
	id, err := workshopIDFromDescriptor(mod)
	if err != nil {
		return "<Workshop ID>"
	}
	return id
}

func palworldRemovedModPath(installDir, workshopID string) string {
	return filepath.Join(installDir, "Mods", ".hearth-removed", workshopID)
}

func findInventoryMod(inventory modmodel.Inventory, id string) (modmodel.Descriptor, error) {
	id = strings.TrimSpace(id)
	for _, mod := range inventory.Mods {
		if strings.EqualFold(mod.ID, id) {
			return mod, nil
		}
	}
	return modmodel.Descriptor{}, fmt.Errorf("%w: 未找到指定模组", panel.ErrNotFound)
}

func workshopIDFromDescriptor(mod modmodel.Descriptor) (string, error) {
	reference := filepath.Clean(filepath.FromSlash(mod.SourceReference))
	prefix := filepath.Join("Mods", "Workshop") + string(filepath.Separator)
	if !strings.HasPrefix(strings.ToLower(reference), strings.ToLower(prefix)) {
		return "", fmt.Errorf("%w: 模组来源目录不在默认 Workshop 目录", panel.ErrUnsafe)
	}
	id := strings.TrimPrefix(reference, prefix)
	if strings.Contains(id, string(filepath.Separator)) || !safeWorkshopID(id) {
		return "", fmt.Errorf("%w: 模组 Workshop 目录标识不安全", panel.ErrUnsafe)
	}
	return id, nil
}

func appendDependencyPlanWarnings(change *modmodel.Change, inventory modmodel.Inventory, mod modmodel.Descriptor) {
	for _, dependency := range mod.Dependencies {
		installed, enabled := false, false
		for _, candidate := range inventory.Mods {
			if strings.EqualFold(candidate.ID, dependency) {
				installed, enabled = true, candidate.Enabled
				break
			}
		}
		switch {
		case !installed:
			change.Warnings = append(change.Warnings, "缺少声明的依赖 "+dependency+"；Hearth 不会自动下载")
		case !enabled:
			change.Warnings = append(change.Warnings, "依赖 "+dependency+" 当前未启用，请先确认加载顺序")
		}
	}
}

func (s *Service) adoptExistingMod(workshopID string, mod modmodel.Descriptor) (modmodel.Inventory, error) {
	managed, previous, warning := readPalworldManagedMods(s.config.InstallDir)
	if warning != "" {
		return modmodel.Inventory{}, fmt.Errorf("%w: %s", panel.ErrUnsafe, warning)
	}
	if _, exists := managed[workshopID]; exists {
		return modmodel.Inventory{}, fmt.Errorf("%w: 该 Workshop 目录已有 Hearth 记录", panel.ErrUnsafe)
	}
	managed[workshopID] = palworldManagedMod{PackageName: mod.ID, InstalledAt: time.Now().UTC()}
	if err := writePalworldManagedMods(s.config.InstallDir, managed); err != nil {
		return modmodel.Inventory{}, fmt.Errorf("record adopted mod: %w", err)
	}
	updated, err := s.ModInventory()
	if err == nil {
		if verified, findErr := findInventoryMod(updated, mod.ID); findErr == nil && verified.Ownership == modmodel.OwnershipHearth {
			return updated, nil
		}
		err = errors.New("接管后的模组未通过往返清单校验")
	}
	if restoreErr := restoreOptionalFile(palworldManagedModsPath(s.config.InstallDir), previous); restoreErr != nil {
		return modmodel.Inventory{}, fmt.Errorf("%v; rollback ownership record: %w", err, restoreErr)
	}
	return modmodel.Inventory{}, err
}

func (s *Service) changeModEnabled(
	mod modmodel.Descriptor,
	enable bool,
	startAndVerify bool,
	report taskReporter,
	registerLog taskLogReporter,
) (modmodel.Inventory, string, error) {
	process, _, err := s.platform.sample(s.config.ProcessName, s.config.InstallDir)
	if err != nil {
		return modmodel.Inventory{}, "", fmt.Errorf("check Palworld process before mod change: %w", err)
	}
	if process.Running {
		return modmodel.Inventory{}, "", fmt.Errorf("%w: 修改模组启用状态前请先停止 Palworld 服务器", panel.ErrUnsafe)
	}
	settingsPath := filepath.Join(s.config.InstallDir, "Mods", "PalModSettings.ini")
	report("读取模组配置", 12, "正在校验 PalModSettings.ini 和当前模组清单")
	previous, err := readOptionalModFile(settingsPath, maxPalworldModSettingsSize)
	if err != nil {
		return modmodel.Inventory{}, "", fmt.Errorf("%w: PalModSettings.ini 无法安全读取", panel.ErrUnsafe)
	}
	updatedSettings, err := mutatePalModSettings(previous, mod.ID, enable, filepath.Join(s.config.InstallDir, "Mods", "Workshop"))
	if err != nil {
		return modmodel.Inventory{}, "", err
	}
	report("变更前备份", 25, "正在备份存档、服务器配置和模组配置")
	snapshot, err := s.createBackup()
	if err != nil {
		return modmodel.Inventory{}, "", fmt.Errorf("backup before mod change: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o700); err != nil {
		return modmodel.Inventory{}, snapshot, err
	}
	process, _, err = s.platform.sample(s.config.ProcessName, s.config.InstallDir)
	if err != nil {
		return modmodel.Inventory{}, snapshot, fmt.Errorf("recheck Palworld process before writing mod settings: %w", err)
	}
	if process.Running {
		return modmodel.Inventory{}, snapshot, fmt.Errorf("%w: 备份期间检测到 Palworld 已启动，已取消配置写入", panel.ErrUnsafe)
	}
	if err := atomicWriteFile(settingsPath, updatedSettings); err != nil {
		return modmodel.Inventory{}, snapshot, err
	}
	report("写入模组配置", 55, "PalModSettings.ini 已原子写入，正在执行往返校验")
	updated, verifyErr := s.ModInventory()
	if verifyErr == nil {
		verified, findErr := findInventoryMod(updated, mod.ID)
		if findErr == nil && verified.Enabled == enable && verified.Ownership == modmodel.OwnershipHearth {
			if !startAndVerify {
				report("配置校验", 98, "模组配置已通过往返校验；服务器保持停止")
				return updated, snapshot, nil
			}
			rollback := func() error {
				return restoreAndVerifyModSettings(settingsPath, previous, mod.ID, mod.Enabled, s.ModInventory)
			}
			return s.startAndVerifyModChange(updated, snapshot, report, registerLog, rollback)
		}
		verifyErr = errors.New("模组启用状态未通过往返清单校验")
	}
	if restoreErr := restoreOptionalFile(settingsPath, previous); restoreErr != nil {
		return modmodel.Inventory{}, snapshot, fmt.Errorf("%v; rollback PalModSettings.ini: %w", verifyErr, restoreErr)
	}
	return modmodel.Inventory{}, snapshot, verifyErr
}

func (s *Service) removeMod(
	mod modmodel.Descriptor,
	workshopID string,
	startAndVerify bool,
	report taskReporter,
	registerLog taskLogReporter,
) (modmodel.Inventory, string, error) {
	settingsPath := filepath.Join(s.config.InstallDir, "Mods", "PalModSettings.ini")
	manifestPath := palworldManagedModsPath(s.config.InstallDir)
	sourcePath := filepath.Join(s.config.InstallDir, "Mods", "Workshop", workshopID)
	quarantinePath := palworldRemovedModPath(s.config.InstallDir, workshopID)

	report("读取移除状态", 12, "正在校验模组配置、管理清单与隔离目录")
	previousSettings, err := readOptionalModFile(settingsPath, maxPalworldModSettingsSize)
	if err != nil {
		return modmodel.Inventory{}, "", fmt.Errorf("%w: PalModSettings.ini 无法安全读取", panel.ErrUnsafe)
	}
	updatedSettings, mutationErr := mutatePalModSettings(
		previousSettings, mod.ID, false, filepath.Join(s.config.InstallDir, "Mods", "Workshop"),
	)
	if errors.Is(mutationErr, errPalModActiveEntryMissing) {
		updatedSettings = previousSettings
	} else if mutationErr != nil {
		return modmodel.Inventory{}, "", mutationErr
	}
	settingsChanged := !bytes.Equal(previousSettings, updatedSettings)

	managed, previousManifest, warning := readPalworldManagedMods(s.config.InstallDir)
	if warning != "" {
		return modmodel.Inventory{}, "", fmt.Errorf("%w: %s", panel.ErrUnsafe, warning)
	}
	entry, owned := managed[workshopID]
	if !owned || !strings.EqualFold(entry.PackageName, mod.ID) {
		return modmodel.Inventory{}, "", fmt.Errorf("%w: 模组管理记录与 Workshop 目录不匹配", panel.ErrUnsafe)
	}
	if err := validateRemovalEndpoints(sourcePath, quarantinePath); err != nil {
		return modmodel.Inventory{}, "", err
	}
	report("移除前备份", 25, "正在备份存档、服务器配置和模组配置")
	snapshot, err := s.createBackup()
	if err != nil {
		return modmodel.Inventory{}, "", fmt.Errorf("backup before mod removal: %w", err)
	}
	if err := validateRemovalEndpoints(sourcePath, quarantinePath); err != nil {
		return modmodel.Inventory{}, snapshot, err
	}
	if err := prepareRemovalQuarantine(s.config.InstallDir, quarantinePath); err != nil {
		return modmodel.Inventory{}, snapshot, err
	}
	process, _, err := s.platform.sample(s.config.ProcessName, s.config.InstallDir)
	if err != nil {
		return modmodel.Inventory{}, snapshot, fmt.Errorf("recheck Palworld process before mod removal: %w", err)
	}
	if process.Running {
		return modmodel.Inventory{}, snapshot, fmt.Errorf("%w: 备份期间检测到 Palworld 已启动，已取消模组移除", panel.ErrUnsafe)
	}

	if settingsChanged {
		report("停用模组配置", 42, "正在从 ActiveModList 移除目标 PackageName")
		if err := atomicWriteFile(settingsPath, updatedSettings); err != nil {
			return modmodel.Inventory{}, snapshot, err
		}
	}
	report("隔离模组目录", 58, "正在将 Workshop 目录原子移动到 Hearth 隔离区")
	if err := os.Rename(sourcePath, quarantinePath); err != nil {
		if settingsChanged {
			if restoreErr := restoreOptionalFile(settingsPath, previousSettings); restoreErr != nil {
				return modmodel.Inventory{}, snapshot, fmt.Errorf("quarantine mod directory: %v; restore settings: %w", err, restoreErr)
			}
		}
		return modmodel.Inventory{}, snapshot, fmt.Errorf("quarantine mod directory: %w", err)
	}
	rollback := func() error {
		return s.rollbackRemovedMod(
			mod, sourcePath, quarantinePath, settingsPath, previousSettings, manifestPath, previousManifest,
		)
	}

	delete(managed, workshopID)
	if err := writePalworldManagedMods(s.config.InstallDir, managed); err != nil {
		if rollbackErr := rollback(); rollbackErr != nil {
			return modmodel.Inventory{}, snapshot, fmt.Errorf("record removed mod: %v; rollback mod state: %w", err, rollbackErr)
		}
		return modmodel.Inventory{}, snapshot, fmt.Errorf("record removed mod: %w", err)
	}
	report("验证隔离结果", 70, "正在确认目标模组已离开运行目录且启用项已移除")
	updated, verifyErr := s.verifyRemovedMod(mod.ID)
	if verifyErr != nil {
		if rollbackErr := rollback(); rollbackErr != nil {
			return modmodel.Inventory{}, snapshot, fmt.Errorf("verify removed mod: %v; rollback mod state: %w", verifyErr, rollbackErr)
		}
		return modmodel.Inventory{}, snapshot, fmt.Errorf("verify removed mod: %w", verifyErr)
	}
	if !startAndVerify {
		report("隔离校验", 98, "模组已移入隔离区；服务器保持停止")
		return updated, snapshot, nil
	}
	return s.startAndVerifyModChange(updated, snapshot, report, registerLog, rollback)
}

func validateRemovalEndpoints(sourcePath, quarantinePath string) error {
	sourceInfo, err := os.Lstat(sourcePath)
	if err != nil {
		return fmt.Errorf("inspect mod directory before removal: %w", err)
	}
	if sourceInfo.Mode()&os.ModeSymlink != 0 || !sourceInfo.IsDir() {
		return fmt.Errorf("%w: 目标模组不是普通 Workshop 目录", panel.ErrUnsafe)
	}
	if _, err := os.Lstat(quarantinePath); err == nil {
		return fmt.Errorf("%w: 该 Workshop ID 已存在隔离副本；请先人工恢复或清理", panel.ErrUnsafe)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	quarantineRoot := filepath.Dir(quarantinePath)
	if rootInfo, err := os.Lstat(quarantineRoot); err == nil {
		if rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
			return fmt.Errorf("%w: 模组隔离路径不是普通目录", panel.ErrUnsafe)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func prepareRemovalQuarantine(installDir, quarantinePath string) error {
	quarantineRoot := filepath.Dir(quarantinePath)
	if err := os.MkdirAll(quarantineRoot, 0o700); err != nil {
		return fmt.Errorf("create mod quarantine directory: %w", err)
	}
	rootInfo, err := os.Lstat(quarantineRoot)
	if err != nil {
		return err
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
		return fmt.Errorf("%w: 模组隔离路径不是普通目录", panel.ErrUnsafe)
	}
	modsRoot, err := filepath.EvalSymlinks(filepath.Join(installDir, "Mods"))
	if err != nil {
		return fmt.Errorf("resolve Mods directory: %w", err)
	}
	resolvedQuarantine, err := filepath.EvalSymlinks(quarantineRoot)
	if err != nil || !pathWithinModRoot(modsRoot, resolvedQuarantine) {
		return fmt.Errorf("%w: 模组隔离路径不在 Palworld Mods 目录内", panel.ErrUnsafe)
	}
	return nil
}

func (s *Service) verifyRemovedMod(packageName string) (modmodel.Inventory, error) {
	inventory, err := s.ModInventory()
	if err != nil {
		return modmodel.Inventory{}, err
	}
	if _, err := findInventoryMod(inventory, packageName); !errors.Is(err, panel.ErrNotFound) {
		if err == nil {
			return modmodel.Inventory{}, errors.New("隔离后的模组仍出现在运行清单中")
		}
		return modmodel.Inventory{}, err
	}
	settings, err := readOptionalModFile(filepath.Join(s.config.InstallDir, "Mods", "PalModSettings.ini"), maxPalworldModSettingsSize)
	if err != nil {
		return modmodel.Inventory{}, err
	}
	if settings != nil {
		_, active, _, parseErr := parsePalModSettings(settings)
		if parseErr != nil {
			return modmodel.Inventory{}, parseErr
		}
		if _, exists := active[strings.ToLower(packageName)]; exists {
			return modmodel.Inventory{}, errors.New("隔离后的模组仍存在于 ActiveModList")
		}
	}
	return inventory, nil
}

func (s *Service) rollbackRemovedMod(
	mod modmodel.Descriptor,
	sourcePath, quarantinePath, settingsPath string,
	previousSettings []byte,
	manifestPath string,
	previousManifest []byte,
) error {
	if _, err := os.Lstat(sourcePath); err == nil {
		return errors.New("原 Workshop 目录已被占用，拒绝覆盖并回滚")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(quarantinePath, sourcePath); err != nil {
		return fmt.Errorf("restore quarantined directory: %w", err)
	}
	if err := restoreOptionalFile(manifestPath, previousManifest); err != nil {
		return fmt.Errorf("restore managed mod manifest: %w", err)
	}
	if err := restoreOptionalFile(settingsPath, previousSettings); err != nil {
		return fmt.Errorf("restore mod settings: %w", err)
	}
	restored, err := s.ModInventory()
	if err != nil {
		return err
	}
	restoredMod, err := findInventoryMod(restored, mod.ID)
	if err != nil {
		return err
	}
	if restoredMod.Ownership != modmodel.OwnershipHearth || restoredMod.Enabled != mod.Enabled {
		return errors.New("恢复后的模组所有权或启用状态未通过往返校验")
	}
	return nil
}

func (s *Service) startAndVerifyModChange(
	updated modmodel.Inventory,
	snapshot string,
	report taskReporter,
	registerLog taskLogReporter,
	rollback func() error,
) (modmodel.Inventory, string, error) {
	report("启动验证", 62, "正在启动 Palworld 以验证变更后的运行健康状态")
	started, startErr := s.startWithProcess(scaleReporter(report, 62, 78), registerLog)
	if startErr != nil {
		process, _, sampleErr := s.platform.sample(s.config.ProcessName, s.config.InstallDir)
		if sampleErr == nil && !process.Running {
			if rollbackErr := rollback(); rollbackErr != nil {
				return modmodel.Inventory{}, snapshot, fmt.Errorf("start verification failed: %v; rollback mod state: %w", startErr, rollbackErr)
			}
			return modmodel.Inventory{}, snapshot, fmt.Errorf("启动验证失败，原模组状态已恢复且服务器保持停止：%w", startErr)
		}
		return modmodel.Inventory{}, snapshot, fmt.Errorf("启动验证失败且无法确认游戏进程已停止；为避免运行中改动模组状态，未执行自动回滚：%w", startErr)
	}

	var healthErr error
	management, managementErr := readManagementSettings(s.config.SettingsFile)
	if managementErr != nil {
		healthErr = fmt.Errorf("read Palworld REST settings for mod verification: %w", managementErr)
	} else if management.RESTEnabled {
		healthErr = s.waitForRESTWithTimeout(scaleReporter(report, 78, 94), s.modHealthTimeout())
	} else {
		healthErr = s.waitForStableProcess(started, s.modProcessStabilityWindow(), scaleReporter(report, 78, 94))
	}
	if healthErr == nil {
		report("启动验证", 98, "游戏进程与健康检查已通过，Palworld 保持运行")
		return updated, snapshot, nil
	}

	report("验证失败回滚", 95, "健康检查失败，正在停止本任务启动的 Palworld 进程")
	if stopErr := s.forceStop(started, scaleReporter(report, 95, 97)); stopErr != nil {
		return modmodel.Inventory{}, snapshot, fmt.Errorf(
			"mod health verification failed: %v; task-started process could not be stopped, configuration was not changed again: %w",
			healthErr, stopErr,
		)
	}
	report("恢复模组状态", 98, "本任务启动的进程已停止，正在恢复变更前模组状态")
	if rollbackErr := rollback(); rollbackErr != nil {
		return modmodel.Inventory{}, snapshot, fmt.Errorf("mod health verification failed: %v; rollback mod state: %w", healthErr, rollbackErr)
	}
	return modmodel.Inventory{}, snapshot, fmt.Errorf("启动健康检查失败；本任务启动的进程已停止，原模组状态已恢复：%w", healthErr)
}

func restoreAndVerifyModSettings(
	settingsPath string,
	previous []byte,
	modID string,
	expectedEnabled bool,
	inventory func() (modmodel.Inventory, error),
) error {
	if err := restoreOptionalFile(settingsPath, previous); err != nil {
		return err
	}
	restored, err := inventory()
	if err != nil {
		return err
	}
	mod, err := findInventoryMod(restored, modID)
	if err != nil {
		return err
	}
	if mod.Enabled != expectedEnabled {
		return errors.New("恢复后的模组状态未通过往返清单校验")
	}
	return nil
}

func (s *Service) waitForStableProcess(expected processSample, duration time.Duration, report taskReporter) error {
	if duration <= 0 {
		duration = 15 * time.Second
	}
	started := time.Now()
	deadline := started.Add(duration)
	for time.Now().Before(deadline) {
		process, _, err := s.platform.sample(s.config.ProcessName, s.config.InstallDir)
		if err != nil {
			return err
		}
		if !process.Running || process.PID != expected.PID || process.StartedAt.IsZero() || !process.StartedAt.Equal(expected.StartedAt) {
			return errors.New("Palworld process exited or changed identity during mod verification")
		}
		progress := int(time.Since(started) * 90 / duration)
		report("进程稳定性检查", min(95, 5+progress), "REST 未启用，正在确认游戏进程持续稳定")
		time.Sleep(min(time.Second, time.Until(deadline)))
	}
	return nil
}

func (s *Service) modHealthTimeout() time.Duration {
	if s.modVerificationTimeout > 0 {
		return s.modVerificationTimeout
	}
	return 90 * time.Second
}

func (s *Service) modProcessStabilityWindow() time.Duration {
	if s.modStabilityWindow > 0 {
		return s.modStabilityWindow
	}
	return 15 * time.Second
}

func readOptionalModFile(path string, maxBytes int64) ([]byte, error) {
	data, err := readBoundedModFile(path, maxBytes)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return data, err
}

func restoreOptionalFile(path string, data []byte) error {
	if data == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return atomicWriteFile(path, data)
}

func mutatePalModSettings(data []byte, packageName string, enable bool, workshopRoot string) ([]byte, error) {
	if !safePalworldPackageName(packageName) {
		return nil, fmt.Errorf("%w: PackageName 格式不安全", panel.ErrInvalid)
	}
	bom := bytes.HasPrefix(data, []byte("\xef\xbb\xbf"))
	text := string(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
	newline := "\n"
	if strings.Contains(text, "\r\n") {
		newline = "\r\n"
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	trailingNewline := strings.HasSuffix(text, "\n")
	text = strings.TrimSuffix(text, "\n")
	lines := []string{}
	if text != "" {
		lines = strings.Split(text, "\n")
	}

	sectionStart, sectionEnd := -1, len(lines)
	sectionCount := 0
	currentSection := ""
	for index, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			if sectionStart >= 0 && sectionEnd == len(lines) {
				sectionEnd = index
			}
			currentSection = strings.TrimSpace(trimmed[1 : len(trimmed)-1])
			if strings.EqualFold(currentSection, "PalModSettings") {
				sectionCount++
				sectionStart, sectionEnd = index, len(lines)
			}
		}
	}
	if sectionCount > 1 {
		return nil, fmt.Errorf("%w: PalModSettings.ini 包含重复的 PalModSettings 段，已拒绝自动修改", panel.ErrUnsafe)
	}
	if sectionStart < 0 {
		if !enable {
			return nil, fmt.Errorf("%w: %w", panel.ErrUnsafe, errPalModActiveEntryMissing)
		}
		if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) != "" {
			lines = append(lines, "")
		}
		lines = append(lines,
			"[PalModSettings]",
			"bGlobalEnableMod=True",
			"WorkshopRootDir="+workshopRoot,
			"ActiveModList="+packageName,
		)
		return encodePalModSettings(lines, newline, true, bom), nil
	}

	globalIndex, rootIndex := -1, -1
	activeTarget := map[int]struct{}{}
	for index := sectionStart + 1; index < sectionEnd; index++ {
		key, value, ok := palModSettingLine(lines[index])
		if !ok {
			continue
		}
		switch {
		case strings.EqualFold(key, "bGlobalEnableMod"):
			if globalIndex >= 0 {
				return nil, fmt.Errorf("%w: PalModSettings.ini 包含重复的 bGlobalEnableMod，已拒绝自动修改", panel.ErrUnsafe)
			}
			globalIndex = index
		case strings.EqualFold(key, "WorkshopRootDir"):
			if rootIndex >= 0 {
				return nil, fmt.Errorf("%w: PalModSettings.ini 包含重复的 WorkshopRootDir，已拒绝自动修改", panel.ErrUnsafe)
			}
			rootIndex = index
			if enable && value != "" && !sameModPath(value, workshopRoot) {
				return nil, fmt.Errorf("%w: 当前 WorkshopRootDir 指向外部目录；为避免改变现有模组来源，Hearth 不会自动覆盖", panel.ErrUnsafe)
			}
		case strings.EqualFold(key, "ActiveModList") && strings.EqualFold(value, packageName):
			activeTarget[index] = struct{}{}
		}
	}

	if !enable {
		if len(activeTarget) == 0 {
			return nil, fmt.Errorf("%w: %w", panel.ErrUnsafe, errPalModActiveEntryMissing)
		}
		filtered := make([]string, 0, len(lines)-len(activeTarget))
		for index, line := range lines {
			if _, remove := activeTarget[index]; !remove {
				filtered = append(filtered, line)
			}
		}
		return encodePalModSettings(filtered, newline, trailingNewline, bom), nil
	}

	if globalIndex >= 0 {
		lines[globalIndex] = replacePalModSettingValue(lines[globalIndex], "True")
	} else {
		insertAt := sectionStart + 1
		lines = insertPalModSettingLine(lines, insertAt, "bGlobalEnableMod=True")
		sectionEnd++
		if rootIndex >= insertAt {
			rootIndex++
		}
		shiftIndexSet(activeTarget, insertAt)
	}
	if rootIndex >= 0 {
		if _, value, _ := palModSettingLine(lines[rootIndex]); value == "" {
			lines[rootIndex] = replacePalModSettingValue(lines[rootIndex], workshopRoot)
		}
	} else {
		insertAt := sectionEnd
		lines = insertPalModSettingLine(lines, insertAt, "WorkshopRootDir="+workshopRoot)
		sectionEnd++
	}
	if len(activeTarget) == 0 {
		lines = insertPalModSettingLine(lines, sectionEnd, "ActiveModList="+packageName)
	}
	return encodePalModSettings(lines, newline, true, bom), nil
}

func palModSettingLine(line string) (string, string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, ";") || strings.HasPrefix(trimmed, "#") {
		return "", "", false
	}
	key, value, ok := strings.Cut(trimmed, "=")
	if !ok {
		return "", "", false
	}
	return strings.TrimSpace(key), strings.TrimSpace(value), true
}

func replacePalModSettingValue(line, value string) string {
	index := strings.IndexByte(line, '=')
	if index < 0 {
		return line
	}
	return line[:index+1] + value
}

func insertPalModSettingLine(lines []string, index int, value string) []string {
	lines = append(lines, "")
	copy(lines[index+1:], lines[index:])
	lines[index] = value
	return lines
}

func shiftIndexSet(indexes map[int]struct{}, insertedAt int) {
	for index := range indexes {
		if index >= insertedAt {
			delete(indexes, index)
			indexes[index+1] = struct{}{}
		}
	}
}

func sameModPath(left, right string) bool {
	left = strings.Trim(strings.TrimSpace(left), `"`)
	right = strings.Trim(strings.TrimSpace(right), `"`)
	return strings.EqualFold(filepath.Clean(left), filepath.Clean(right))
}

func encodePalModSettings(lines []string, newline string, trailingNewline, bom bool) []byte {
	text := strings.Join(lines, newline)
	if trailingNewline || len(lines) > 0 {
		text += newline
	}
	data := []byte(text)
	if bom {
		data = append([]byte("\xef\xbb\xbf"), data...)
	}
	return data
}
