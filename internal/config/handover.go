package config

import (
	"fmt"
	"io/fs"
	"strings"
)

const DefaultHandoverPath = ".DONOTCOMMIT/HANDOVER.md"

func (c UserConfig) HandoverLocation() string {
	if c.HandoverPath == "" {
		return DefaultHandoverPath
	}
	return c.HandoverPath
}

// The location doubles as a literal, root-anchored Git exclusion.
func ValidateHandoverPath(path string) error {
	if !fs.ValidPath(path) || path == "." || strings.ContainsAny(path, "\\\x00\r\n*?[]") || strings.TrimSpace(path) != path {
		return fmt.Errorf("handover_path must be a worktree-relative file path without wildcards or traversal")
	}
	for _, part := range strings.Split(path, "/") {
		if strings.EqualFold(part, ".git") {
			return fmt.Errorf("handover_path cannot be inside .git")
		}
	}
	return nil
}
