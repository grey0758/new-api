package model_setting

import "testing"

func TestFlowImageModelsUseGeminiImageConversion(t *testing.T) {
	for _, model := range []string{
		"gemini-3.1-flash-image-square",
		"gemini-3.1-flash-image-landscape-2k",
		"gemini-3.0-pro-image-square-4k",
		"gemini-nano-banana-3-landscape-2k",
	} {
		if !IsGeminiModelSupportImagine(model) {
			t.Fatalf("Flow image model %q was rejected by Gemini conversion", model)
		}
	}
	if IsGeminiModelSupportImagine("gemini-3.1-flash-text") {
		t.Fatal("text model must not enter image conversion")
	}
}
