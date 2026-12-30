package system_setting

import "strings"

// Deployment configuration is authoritative. The inbound Host header is not.
func ImagePrimaryChannel() int {
	switch strings.TrimRight(ServerAddress, "/") {
	case "https://video.opencodex.uk":
		return 11
	case "https://video.open-codex.com":
		return 10
	}
	return 0
}

func StandardImageName(name string) bool {
	switch name {
	case "openai/gpt-image-2", "openai/gpt-image-2.5-flare", "openai/gpt-image-2.5-sunburst", "openai/gpt-image-2.6-flare", "openai/gpt-image-2.6-sunburst":
		return true
	}
	return false
}

// Hide only known compatibility names, and only for lists with all five
// canonical choices. Limited keys must still see their actual allowlist.
func PublicImageCatalog[T any](items []T, name func(T) string) []T {
	if ImagePrimaryChannel() == 0 {
		return items
	}
	seen := make(map[string]bool)
	for _, item := range items {
		if id := name(item); StandardImageName(id) {
			seen[id] = true
		}
	}
	if len(seen) != 5 {
		return items
	}
	result := make([]T, 0, len(items))
	for _, item := range items {
		switch strings.TrimPrefix(name(item), "cg2a-") {
		case "image-2", "gpt-image-2", "gpt-image-2-vip", "gpt-image-2-2k", "gpt-image-2-4k", "gpt-image-2.5", "gpt-image-2.5-flare", "gpt-image-2.5-sunburst", "gpt-image-2.6", "gpt-image-2.6-flare", "gpt-image-2.6-sunburst":
			continue
		}
		result = append(result, item)
	}
	return result
}
