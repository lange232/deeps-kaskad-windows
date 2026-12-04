package dashboard

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"deepskaskad/windows/kaskad"
)

var (
	// ErrGroupName reports an empty or overlong group name.
	ErrGroupName = errors.New("enter a group name")
	// ErrGroupExists reports a duplicate group name.
	ErrGroupExists = errors.New("a group with this name already exists")
)

// MaxGroupName caps the visible group name.
const MaxGroupName = 40

// CopyGroups clones group names and their application lists.
func CopyGroups(groups []kaskad.AppGroup) []kaskad.AppGroup {
	out := make([]kaskad.AppGroup, 0, len(groups))
	for _, group := range groups {
		out = append(out, kaskad.AppGroup{Name: group.Name, Apps: slices.Clone(group.Apps)})
	}
	return out
}

// GroupNames returns the display order without the members.
func GroupNames(groups []kaskad.AppGroup) []Group {
	rows := make([]Group, 0, len(groups))
	for _, group := range groups {
		rows = append(rows, Group{Name: group.Name})
	}
	return rows
}

// GroupOf returns the group that owns a path, or an empty string.
func GroupOf(groups []kaskad.AppGroup, path string) string {
	key := AppKey(path)
	for _, group := range groups {
		for _, member := range group.Apps {
			if AppKey(member) == key {
				return group.Name
			}
		}
	}
	return ""
}

// GroupMembers returns the stored members of one group.
func GroupMembers(groups []kaskad.AppGroup, name string) []string {
	for _, group := range groups {
		if strings.EqualFold(group.Name, name) {
			return slices.Clone(group.Apps)
		}
	}
	return nil
}

// SaveGroup creates or renames a group and replaces its membership. An
// executable belongs to one group: a path listed here is removed from the
// other groups. Empty groups stay so they can be filled later.
func SaveGroup(groups []kaskad.AppGroup, name, newName string, apps []string) ([]kaskad.AppGroup, error) {
	name = strings.TrimSpace(name)
	newName = strings.TrimSpace(newName)
	if newName == "" {
		newName = name
	}
	if name == "" || len([]rune(newName)) > MaxGroupName {
		return groups, ErrGroupName
	}
	index := -1
	for i := range groups {
		if strings.EqualFold(groups[i].Name, name) {
			index = i
			break
		}
	}
	for i := range groups {
		if i != index && strings.EqualFold(groups[i].Name, newName) {
			return groups, ErrGroupExists
		}
	}
	if index < 0 {
		groups = append(groups, kaskad.AppGroup{Name: newName})
		index = len(groups) - 1
	} else {
		groups[index].Name = newName
	}

	members := make(map[string]bool, len(apps))
	for _, path := range apps {
		members[AppKey(path)] = true
	}
	for i := range groups {
		if i == index {
			continue
		}
		groups[i].Apps = slices.DeleteFunc(groups[i].Apps, func(path string) bool {
			return members[AppKey(path)]
		})
	}

	cleaned := groups[index].Apps[:0]
	seen := make(map[string]bool, len(apps))
	for _, path := range apps {
		path = filepath.Clean(strings.TrimSpace(path))
		key := AppKey(path)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		cleaned = append(cleaned, path)
	}
	groups[index].Apps = cleaned
	return groups, nil
}

// DeleteGroup removes a group; its applications stay selected and become
// ungrouped.
func DeleteGroup(groups []kaskad.AppGroup, name string) []kaskad.AppGroup {
	return slices.DeleteFunc(groups, func(group kaskad.AppGroup) bool {
		return strings.EqualFold(group.Name, name)
	})
}
