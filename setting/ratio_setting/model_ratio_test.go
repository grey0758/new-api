package ratio_setting

import "testing"

func TestGPT56CompletionRatio(t *testing.T) {
	models := []string{
		"gpt-5.6-luna",
		"gpt-5.6-sol",
		"gpt-5.6-terra",
	}

	for _, model := range models {
		t.Run(model, func(t *testing.T) {
			if got := GetCompletionRatio(model); got != 6 {
				t.Fatalf("GetCompletionRatio(%q) = %v, want 6", model, got)
			}
		})
	}
}

func TestGRSAICompletionPrices(t *testing.T) {
	before := CompletionRatio2JSONString()
	t.Cleanup(func() { _ = UpdateCompletionRatioByJSONString(before) })
	for model, ratio := range map[string]float64{"gpt-5.6-sol": 13.0 / 2.2, "gpt-5.6-terra": 5.2 / 0.9} {
		completionRatioMap.Set(model, ratio)
		if got := GetCompletionRatioInfo(model); got.Locked || got.Ratio != ratio || GetCompletionRatio(model) != ratio {
			t.Fatalf("incorrect configured price for %s: %+v", model, got)
		}
	}
}
