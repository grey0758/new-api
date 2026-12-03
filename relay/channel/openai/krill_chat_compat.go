package openai

import (
	"bytes"
	"io"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// IsKrillChannel matches the configured direct route and the two Sub2API routes.
func IsKrillChannel(channelID int, baseURL string) bool {
	switch channelID {
	case 47:
		return isKrillCodexBaseURL(baseURL)
	case 84, 85:
		return isKrillSub2APIBaseURL(baseURL)
	default:
		return false
	}
}

func isKrillSub2APIBaseURL(baseURL string) bool {
	switch strings.TrimRight(baseURL, "/") {
	case "http://sub2api-krill:8080", "http://sub2api-krill-green:8080",
		"https://sub2api.9gpt.net", "https://sub2api.opencodex.uk":
		return true
	default:
		return false
	}
}

// Krill rejects the explicit none setting for gpt-6.1-sol. Preserve the
// original request shape because these channels can pass through Chat bodies.
func normalizeKrillChatEffort(body io.Reader) (io.Reader, error) {
	raw, err := io.ReadAll(body)
	if err != nil {
		return nil, err
	}
	if !gjson.ValidBytes(raw) {
		return bytes.NewReader(raw), nil
	}
	root := gjson.ParseBytes(raw)
	model, effort := root.Get("model"), root.Get("reasoning_effort")
	if model.Str != "gpt-6.1-sol" || effort.Type != gjson.String || effort.Str != "none" {
		return bytes.NewReader(raw), nil
	}
	// Leave ambiguous duplicate fields to the upstream validator.
	var relevantFields int
	root.ForEach(func(key, _ gjson.Result) bool {
		if key.Str == "model" || key.Str == "reasoning_effort" {
			relevantFields++
		}
		return relevantFields <= 2
	})
	if relevantFields != 2 {
		return bytes.NewReader(raw), nil
	}
	updated, err := sjson.SetBytes(raw, "reasoning_effort", "low")
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(updated), nil
}
