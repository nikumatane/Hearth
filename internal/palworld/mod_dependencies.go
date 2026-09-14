package palworld

import (
	"fmt"
	"strings"

	modmodel "hearth/internal/mods"
	"hearth/internal/panel"
)

// Dependency checks use only declared PackageNames. They do not execute mod
// code, infer version constraints, or install dependencies as a side effect.
func validateModDependencies(inventory modmodel.Inventory, mod modmodel.Descriptor, action modmodel.Action) error {
	if action == modmodel.ActionDisable || action == modmodel.ActionRemove {
		for _, candidate := range inventory.Mods {
			if !candidate.Enabled || strings.EqualFold(candidate.ID, mod.ID) {
				continue
			}
			for _, dependency := range candidate.Dependencies {
				if strings.EqualFold(dependency, mod.ID) {
					return fmt.Errorf("%w: %s 仍被已启用的模组 %s 依赖，请先停用依赖它的模组", panel.ErrUnsafe, mod.ID, candidate.ID)
				}
			}
		}
		return nil
	}
	if action != modmodel.ActionEnable {
		return nil
	}
	byID := make(map[string]modmodel.Descriptor, len(inventory.Mods))
	for _, candidate := range inventory.Mods {
		byID[strings.ToLower(candidate.ID)] = candidate
	}
	visiting, visited := map[string]bool{}, map[string]bool{}
	var visit func(modmodel.Descriptor) error
	visit = func(current modmodel.Descriptor) error {
		key := strings.ToLower(current.ID)
		if visiting[key] {
			return fmt.Errorf("%w: 模组 %s 的声明依赖存在循环，请先修正模组依赖", panel.ErrUnsafe, current.ID)
		}
		if visited[key] {
			return nil
		}
		visiting[key] = true
		for _, name := range current.Dependencies {
			dependency, found := byID[strings.ToLower(name)]
			if !found {
				return fmt.Errorf("%w: %s 缺少声明的依赖 %s，请先安装并启用该依赖", panel.ErrUnsafe, current.ID, name)
			}
			if err := visit(dependency); err != nil {
				return err
			}
			if !dependency.Enabled {
				return fmt.Errorf("%w: %s 的依赖 %s 尚未启用，请先启用该依赖", panel.ErrUnsafe, current.ID, dependency.ID)
			}
			if dependency.Compatibility != modmodel.CompatibilitySupported {
				return fmt.Errorf("%w: 依赖 %s 未明确声明服务端兼容性", panel.ErrUnsafe, dependency.ID)
			}
		}
		visiting[key] = false
		visited[key] = true
		return nil
	}
	return visit(mod)
}
