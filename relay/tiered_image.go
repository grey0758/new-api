package relay

import (
	"fmt"
	"math"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
)

func trustedImageReceipt(c *gin.Context, info *relaycommon.RelayInfo, req *dto.ImageRequest) bool {
	if !helper.TieredImageRoute(info.OriginModelName) {
		if helper.TieredImageSite() {
			return false
		}
		return info.ChannelId == 8 || info.ChannelId == 10
	}
	if req == nil || info.ChannelId != system_setting.ImagePrimaryChannel() || strings.TrimRight(info.ChannelBaseUrl, "/") != "https://chatgpt2api.opencodex.uk" ||
		info.RetryIndex != 0 ||
		(req.N != nil && *req.N != 1) || !ChatGPTReplacementImageRequestSupported(req) {
		return false
	}
	if _, pinned := c.Get("specific_channel_id"); pinned {
		return false
	}
	if form := c.Request.MultipartForm; form != nil && (len(form.File["mask"]) != 0 || len(form.Value["mask"]) != 0 ||
		form.Value["stream"] != nil || form.Value["background"] != nil ||
		!oneOf(strings.ToLower(c.Request.PostForm.Get("output_format")), "", "png")) {
		return false
	}
	if len(req.Extra["mask"]) != 0 || (len(req.Extra["stream"]) != 0 && string(req.Extra["stream"]) != "false") {
		return false
	}
	return true
}

// Honor the public suffix, an explicit size tier or a documented HD preset.
// Plain 1920x1088 is a native aspect hint. A quality level alone is not a tier.
func imageTier(request *dto.ImageRequest, public string) (string, string, error) {
	tier := ""
	for _, suffix := range []string{"2k", "4k"} {
		if strings.HasSuffix(public, "-"+suffix) {
			tier = suffix
		}
	}
	size := strings.ToLower(strings.TrimSpace(request.Size))
	var resolution, ratio string
	for _, field := range []struct {
		name string
		dest *string
	}{
		{"resolution", &resolution}, {"imageSize", &resolution}, {"aspect_ratio", &ratio}, {"aspectRatio", &ratio},
	} {
		if raw := request.Extra[field.name]; len(raw) != 0 {
			var v string
			if common.Unmarshal(raw, &v) != nil {
				return "", "", fmt.Errorf("invalid %s", field.name)
			}
			v = strings.ToLower(strings.TrimSpace(v))
			if *field.dest != "" && *field.dest != v {
				return "", "", fmt.Errorf("conflicting image dimensions")
			}
			*field.dest = v
		}
	}
	for _, v := range []string{resolution, size, strings.ToLower(request.Quality)} {
		if v == "2k" || v == "4k" {
			if tier != "" && tier != v {
				return "", "", fmt.Errorf("conflicting image tiers")
			}
			tier = v
		}
	}
	if resolution != "" && !oneOf(resolution, "native", "1k", "2k", "4k") {
		return "", "", fmt.Errorf("unsupported image resolution")
	}
	if size == "auto" || oneOf(size, "1k", "2k", "4k") {
		size = ""
	}
	if ratio != "" {
		if size != "" && size != "1024x1024" && size != ratio {
			return "", "", fmt.Errorf("conflicting image size and aspect ratio")
		}
		size = ratio
	}
	if tier != "" && oneOf(resolution, "native", "1k") {
		return "", "", fmt.Errorf("conflicting image tiers")
	}
	if tier == "2k" && oneOf(size, "3840x2160", "2160x3840", "4096x4096", "4096x2304", "2304x4096") {
		return "", "", fmt.Errorf("4K size conflicts with 2K tier")
	}
	if tier == "" {
		switch size {
		case "2560x1440", "1440x2560":
			tier = "2k"
		case "3840x2160", "2160x3840":
			tier = "4k"
		default:
			var w, h int
			if _, err := fmt.Sscanf(size, "%dx%d", &w, &h); err == nil && w > 0 && h > 0 && fmt.Sprintf("%dx%d", w, h) == size {
				switch max(w, h) {
				case 2048:
					tier = "2k"
				case 4096:
					tier = "4k"
				}
			}
		}
	}
	return tier, size, nil
}

// The backup's VIP presets have a lower maximum pixel count than the
// primary's square tiled images. Keep the aspect and use the matching tier.
func tieredBackupSize(size, tier string) (string, error) {
	if size == "" {
		return openai.GrsaiHDSize("1:1", tier), nil
	}
	if tier == "2k" && oneOf(size, "2560x1440", "1440x2560") {
		return size, nil
	}
	var w, h int
	_, err := fmt.Sscanf(size, "%dx%d", &w, &h)
	for _, r := range [][2]int{{1, 1}, {16, 9}, {9, 16}, {4, 3}, {3, 4}, {3, 2}, {2, 3}, {21, 9}, {9, 21}} {
		ratio := fmt.Sprintf("%d:%d", r[0], r[1])
		if size == ratio || (err == nil && w > 0 && h > 0 && fmt.Sprintf("%dx%d", w, h) == size && math.Abs(float64(w)/float64(h)*float64(r[1])/float64(r[0])-1) < 0.012) {
			return openai.GrsaiHDSize(ratio, tier), nil
		}
	}
	return "", fmt.Errorf("unsupported HD aspect ratio")
}

func selectTieredImage(info *relaycommon.RelayInfo, source, req *dto.ImageRequest) error {
	if !helper.TieredGPTImage(info.OriginModelName) || (info.ChannelId != 11 && info.ChannelId != 10 && info.ChannelId != 2) {
		return nil
	}
	if system_setting.StandardImageName(info.OriginModelName) {
		return selectStandardImage(info, source, req)
	}
	if system_setting.ImagePrimaryChannel() == 10 {
		return nil
	}
	tier, size, err := imageTier(source, info.OriginModelName)
	if err != nil {
		return err
	}
	if tier == "" {
		if size != "" {
			req.Size = size
		}
		return nil
	}
	if info.ChannelId == 11 {
		if _, err := tieredBackupSize(size, tier); err != nil {
			return err
		}
		req.Model = "gpt-image-2-" + tier
		if size != "" {
			req.Size = size
		}
	} else {
		if oneOf(req.Model, "gpt-image-2", "gpt-image-2.5", "gpt-image-2.6") {
			req.Model = "gpt-image-2-vip"
		}
		req.Size, err = tieredBackupSize(size, tier)
		if err != nil {
			return err
		}
	}
	info.UpstreamModelName = req.Model
	info.IsModelMapped = info.OriginModelName != req.Model
	return nil
}

// The web engine recognizes exact tiled dimensions. A supplier pixel preset
// (notably 2880x2880) must never turn into a native-resolution prompt hint.
type imageShape struct{ ratio, native, two, four string }

var imageShapes = []imageShape{
	{"1:1", "1024x1024", "2048x2048", "4096x4096"},
	{"16:9", "1280x720", "2048x1152", "3840x2160"},
	{"9:16", "720x1280", "1152x2048", "2160x3840"},
	{"4:3", "1152x864", "2048x1536", "4096x3072"},
	{"3:4", "864x1152", "1536x2048", "3072x4096"},
	{"3:2", "1536x1024", "2048x1365", "4096x2731"},
	{"2:3", "1024x1536", "1365x2048", "2731x4096"},
	{"21:9", "1456x624", "2048x878", "4096x1755"},
	{"9:21", "624x1456", "878x2048", "1755x4096"},
	{"5:4", "1120x896", "", ""}, {"4:5", "896x1120", "", ""},
	{"1:2", "768x1536", "", ""}, {"2:1", "1536x768", "", ""},
	{"1:3", "688x2048", "", ""}, {"3:1", "2048x688", "", ""},
}

func standardImageDimensions(src *dto.ImageRequest, name string) (primary, backup string, err error) {
	copyReq := *src
	copyReq.Quality = "" // quality and size are independent
	raw := strings.ToLower(strings.TrimSpace(src.Size))
	// A 2048px panoramic preset can also denote the smallest supported size.
	if raw == "2048x688" || raw == "688x2048" {
		copyReq.Size = ""
	}
	tier, size, err := imageTier(&copyReq, name)
	if err != nil {
		return "", "", err
	}
	if size == "" && (raw == "2048x688" || raw == "688x2048") {
		size = raw
	}
	if size == "" {
		size = "1:1"
	}
	for _, shape := range imageShapes {
		s2 := openai.GrsaiHDSize(shape.ratio, "2k")
		s4 := openai.GrsaiHDSize(shape.ratio, "4k")
		var inferred string
		switch {
		case size == shape.ratio || size == shape.native:
		case size == shape.two || size == s2:
			inferred = "2k"
		case size == shape.four || size == s4:
			inferred = "4k"
		case shape.ratio == "16:9" && oneOf(size, "4096x2304", "2560x1440", "1920x1088", "1920x1080", "1672x941"):
		case shape.ratio == "9:16" && oneOf(size, "2304x4096", "1440x2560", "1088x1920", "1080x1920", "941x1672"):
		case shape.ratio == "4:3" && oneOf(size, "1365x1024", "1443x1090"):
		case shape.ratio == "3:4" && oneOf(size, "1024x1365", "1090x1443"):
		default:
			continue
		}
		if inferred != "" {
			if tier != "" && tier != inferred {
				return "", "", fmt.Errorf("conflicting image tiers")
			}
			tier = inferred
		}
		if tier != "" && (name == "openai/gpt-image-2" || raw == "1k") {
			return "", "", fmt.Errorf("1K image request conflicts with HD size")
		}
		switch tier {
		case "2k":
			if oneOf(size, "2560x1440", "1440x2560") {
				return size, size, nil
			}
			return shape.two, s2, nil
		case "4k":
			return shape.four, s4, nil
		default:
			if name == "openai/gpt-image-2" {
				return shape.native, shape.ratio, nil
			}
			return shape.native, shape.native, nil
		}
	}
	// A custom Studio canvas such as 970x600 is a composition hint. Keep
	// native hints unchanged rather than silently substituting a square.
	var w, h int
	if _, e := fmt.Sscanf(size, "%dx%d", &w, &h); e == nil && w > 0 && h > 0 && fmt.Sprintf("%dx%d", w, h) == size && tier == "" && max(w, h) < 2048 {
		return size, size, nil
	}
	return "", "", fmt.Errorf("unsupported image size or aspect ratio")
}

func TieredImageChannelSupported(channel int, name string, req *dto.ImageRequest) bool {
	if channel != system_setting.ImagePrimaryChannel() {
		return true
	}
	if !ChatGPTReplacementImageRequestSupported(req) {
		return false
	}
	if !system_setting.StandardImageName(name) {
		return true
	}
	primary, _, err := standardImageDimensions(req, name)
	return err != nil || primary != ""
}
func selectStandardImage(info *relaycommon.RelayInfo, src, req *dto.ImageRequest) error {
	primary, backup, err := standardImageDimensions(src, info.OriginModelName)
	if err != nil {
		return err
	}
	req.Size = primary
	if info.ChannelId == 2 {
		req.Size = backup
	}
	if req.Size == "" {
		return fmt.Errorf("unsupported image size for this channel")
	}
	return nil
}
