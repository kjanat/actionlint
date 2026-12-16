package permissions

import "slices"

func Scopes() map[string][]string {
	result := make(map[string][]string, len(accessLevelsByPermissionScope))
	for name, levels := range accessLevelsByPermissionScope {
		result[name] = slices.Clone(levels)
	}
	return result
}
