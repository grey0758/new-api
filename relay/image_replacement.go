package relay

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

// FlowReplacementImageModel selects only the Flow variants with a matching
// generation contract. Edits and advanced output formats remain on GRSAI.
func FlowReplacementImageModel(model string, request *dto.ImageRequest) (string, bool) {
	if request == nil || (request.N != nil && *request.N != 1) ||
		len(request.Image) != 0 || len(request.Background) != 0 ||
		len(request.OutputFormat) != 0 || len(request.ExtraFields) != 0 {
		return "", false
	}
	for key := range request.Extra {
		if key != "imageSize" && key != "aspectRatio" {
			return "", false
		}
	}
	base := ""
	fixedTier := ""
	switch model {
	case "nano-banana-2", "nano-banana-2.1", "google/gemini-nano-banana-2.1",
		"google/gemini-3.1-flash-image", "google/gemini-3.1-flash-image-preview":
		base = "gemini-3.1-flash-image"
	case "nano-banana-2-cl":
		base, fixedTier = "gemini-3.1-flash-image", "1k"
	case "nano-banana-2-2k-cl":
		base, fixedTier = "gemini-3.1-flash-image", "2k"
	case "nano-banana-2-4k-cl":
		base, fixedTier = "gemini-3.1-flash-image", "4k"
	case "nano-banana-pro", "google/gemini-3-pro-image", "google/gemini-3-pro-image-preview":
		base = "gemini-3.0-pro-image"
	case "nano-banana-3", "google/gemini-nano-banana-3":
		base = "gemini-nano-banana-3"
	default:
		return "", false
	}
	ratio, sizeTier, ok := flowImageSize(request.Size)
	if !ok {
		return "", false
	}
	tier := sizeTier
	if fixedTier != "" && strings.TrimSpace(request.Size) == "" {
		tier = fixedTier
	}
	if raw := request.Extra["aspectRatio"]; len(raw) > 0 {
		var extraRatio string
		sizeIsTier := oneOf(strings.ToLower(strings.TrimSpace(request.Size)), "1k", "2k", "4k")
		if json.Unmarshal(raw, &extraRatio) != nil || (request.Size != "" && !sizeIsTier && extraRatio != ratio) {
			return "", false
		}
		ratio = extraRatio
	}
	if raw := request.Extra["imageSize"]; len(raw) > 0 {
		var extraTier string
		if json.Unmarshal(raw, &extraTier) != nil || !oneOf(strings.ToLower(extraTier), "1k", "2k", "4k") {
			return "", false
		}
		if strings.TrimSpace(request.Size) != "" && sizeTier != "1k" && strings.ToLower(extraTier) != sizeTier {
			return "", false
		}
		tier = strings.ToLower(extraTier)
	}
	quality := strings.ToLower(strings.TrimSpace(request.Quality))
	switch quality {
	case "", "standard", "auto":
	case "hd", "2k":
		tier = "2k"
	case "4k":
		tier = "4k"
	case "1k":
		tier = "1k"
	default:
		return "", false
	}
	if fixedTier != "" && tier != fixedTier {
		return "", false
	}
	aspect := map[string]string{"1:1": "square", "16:9": "landscape", "9:16": "portrait", "4:3": "four-three", "3:4": "three-four"}[ratio]
	if aspect == "" {
		return "", false
	}
	if base == "gemini-nano-banana-3" {
		if ratio != "16:9" || tier != "2k" {
			return "", false
		}
		return base + "-landscape-2k", true
	}
	selected := base + "-" + aspect
	if tier != "1k" {
		selected += "-" + tier
	}
	return selected, true
}

// SelectedImagePrice uses the exact upstream variant for image billing. The
// public model name can be shared by channels with different size tariffs.
func SelectedImagePrice(channelID int, publicModel, modelMapping string, request *dto.ImageRequest) (float64, bool, error) {
	// This installation sells fixed-price public aliases on both routes.
	if helper.TieredImageSite() {
		return 0, false, nil
	}
	if channelID != 2 && channelID != 8 && channelID != 10 {
		return 0, false, nil
	}
	upstream, _, err := helper.ResolveMappedModelName(publicModel, modelMapping)
	if err != nil {
		return 0, false, err
	}
	if channelID == 8 {
		if selected, ok := FlowReplacementImageModel(publicModel, request); ok {
			upstream = selected
		}
	}
	price, ok := ratio_setting.GetModelPrice(upstream, false)
	return price, ok, nil
}

// ChatGPTReplacementImageRequestSupported keeps formats that the web image
// gateway cannot emit on the original supplier route.
func ChatGPTReplacementImageRequestSupported(request *dto.ImageRequest) bool {
	if request == nil || len(request.OutputCompression) != 0 ||
		len(request.PartialImages) != 0 || len(request.Background) != 0 {
		return false
	}
	if len(request.OutputFormat) == 0 {
		return true
	}
	var format string
	return json.Unmarshal(request.OutputFormat, &format) == nil &&
		(format == "" || strings.EqualFold(format, "png"))
}

func normalizeFlowReplacementRequest(request *dto.ImageRequest, upstreamModel string) {
	for ratio, suffix := range map[string]string{
		"1:1": "square", "16:9": "landscape", "9:16": "portrait",
		"4:3": "four-three", "3:4": "three-four",
	} {
		if strings.Contains(upstreamModel, "-"+suffix) {
			request.Size = ratio
			break
		}
	}
	switch {
	case strings.HasSuffix(upstreamModel, "-4k"):
		request.Quality = "4K"
	case strings.HasSuffix(upstreamModel, "-2k"):
		request.Quality = "2K"
	default:
		request.Quality = "1K"
	}
}

func oneOf(value string, options ...string) bool {
	for _, option := range options {
		if value == option {
			return true
		}
	}
	return false
}

func flowImageSize(size string) (string, string, bool) {
	size = strings.ToLower(strings.TrimSpace(strings.ReplaceAll(size, "×", "x")))
	if size == "" || size == "1k" || size == "2k" || size == "4k" {
		tier := "1k"
		if size != "" {
			tier = size
		}
		return "1:1", tier, true
	}
	if oneOf(size, "1:1", "16:9", "9:16", "4:3", "3:4") {
		return size, "1k", true
	}
	var width, height int
	if _, err := fmt.Sscanf(size, "%dx%d", &width, &height); err != nil || fmt.Sprintf("%dx%d", width, height) != size || width < 256 || height < 256 || width > 4096 || height > 4096 {
		return "", "", false
	}
	actual := float64(width) / float64(height)
	ratio := ""
	best := 0.035
	for name, expected := range map[string]float64{"1:1": 1, "16:9": 16.0 / 9, "9:16": 9.0 / 16, "4:3": 4.0 / 3, "3:4": 3.0 / 4} {
		if difference := math.Abs(actual - expected); difference < best {
			best, ratio = difference, name
		}
	}
	if ratio == "" {
		return "", "", false
	}
	maximum := width
	if height > maximum {
		maximum = height
	}
	if maximum >= 3500 {
		return ratio, "4k", true
	}
	if maximum >= 1900 {
		return ratio, "2k", true
	}
	return ratio, "1k", true
}
