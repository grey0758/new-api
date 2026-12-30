package helper

import (
	"github.com/QuantumNous/new-api/setting/system_setting"
	"strings"
)

// The two media installations have distinct channel inventories. Use the
// operator-configured site identity, never an incoming Host header.
func TieredImageSite() bool {
	return system_setting.ImagePrimaryChannel() == 11
}

func TieredGPTImage(name string) bool {
	if system_setting.StandardImageName(name) {
		return true
	}
	if strings.HasPrefix(name, "cg2a-") {
		switch strings.TrimPrefix(name, "cg2a-") {
		case "gpt-image-2", "gpt-image-2-2k", "gpt-image-2-4k", "gpt-image-2.5-flare", "gpt-image-2.5-sunburst", "gpt-image-2.6-flare", "gpt-image-2.6-sunburst":
			return true
		}
		return false
	}
	switch name {
	case "image-2", "gpt-image-2", "gpt-image-2-2k", "gpt-image-2-4k", "gpt-image-2-vip",
		"gpt-image-2.5", "gpt-image-2.5-flare", "gpt-image-2.5-sunburst":
		return true
	}
	return false
}

// Keep existing Flow and legacy pricing behavior at the other installation.
func TieredImageRoute(name string) bool {
	switch system_setting.ImagePrimaryChannel() {
	case 11:
		return TieredGPTImage(name)
	case 10:
		return system_setting.StandardImageName(name) || name == "gpt-image-2.5"
	}
	return false
}
