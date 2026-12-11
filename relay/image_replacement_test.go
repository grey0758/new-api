package relay

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

func TestFlowReplacementImageModel(t *testing.T) {
	cases := []struct {
		name, model, size, quality, want string
		extra                            map[string]json.RawMessage
	}{
		{name: "flash square 1k", model: "nano-banana-2", want: "gemini-3.1-flash-image-square"},
		{name: "flash landscape 2k", model: "nano-banana-2", size: "2720x1530", want: "gemini-3.1-flash-image-landscape-2k"},
		{name: "flash portrait 4k", model: "nano-banana-2", size: "9:16", quality: "4K", want: "gemini-3.1-flash-image-portrait-4k"},
		{name: "pro 2k", model: "nano-banana-pro", size: "2048x2048", want: "gemini-3.0-pro-image-square-2k"},
		{name: "cl defaults to own tier", model: "nano-banana-2-4k-cl", want: "gemini-3.1-flash-image-square-4k"},
		{name: "banana3 proven contract", model: "nano-banana-3", size: "16:9", quality: "2K", want: "gemini-nano-banana-3-landscape-2k"},
		{name: "banana3 unsupported 4k", model: "nano-banana-3", size: "16:9", quality: "4K"},
		{name: "official banana3 supported variant", model: "google/gemini-nano-banana-3", size: "16:9", quality: "2K", want: "gemini-nano-banana-3-landscape-2k"},
		{name: "official banana3 default unsupported", model: "google/gemini-nano-banana-3"},
		{name: "official banana21 substitution", model: "google/gemini-nano-banana-2.1", size: "2048x2048", want: "gemini-3.1-flash-image-square-2k"},
		{name: "official flash", model: "google/gemini-3.1-flash-image", size: "4096x4096", want: "gemini-3.1-flash-image-square-4k"},
		{name: "official pro", model: "google/gemini-3-pro-image", size: "2048x2048", want: "gemini-3.0-pro-image-square-2k"},
		{name: "unsupported ratio", model: "nano-banana-2", size: "21:9"},
		{name: "unknown model", model: "nano-banana-2.2"},
		{name: "conflicting cl resolution", model: "nano-banana-2-2k-cl", size: "4K"},
		{name: "tier and ratio extras", model: "nano-banana-3", size: "2K", extra: map[string]json.RawMessage{"aspectRatio": []byte(`"16:9"`)}, want: "gemini-nano-banana-3-landscape-2k"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := FlowReplacementImageModel(tc.model, &dto.ImageRequest{Size: tc.size, Quality: tc.quality, Extra: tc.extra})
			if ok != (tc.want != "") || got != tc.want {
				t.Fatalf("got %q/%v, want %q", got, ok, tc.want)
			}
		})
	}
}

func TestSelectedImagePriceUsesActualChannelAndResolution(t *testing.T) {
	before := ratio_setting.ModelPrice2JSONString()
	defer func() {
		if err := ratio_setting.UpdateModelPriceByJSONString(before); err != nil {
			t.Fatal(err)
		}
	}()
	prices := `{"gemini-3.1-flash-image-square":0.12,"gemini-3.1-flash-image-square-4k":0.30,"nano-banana-2":0.12,"gpt-image-2.6-flare":0.26}`
	if err := ratio_setting.UpdateModelPriceByJSONString(prices); err != nil {
		t.Fatal(err)
	}
	request := &dto.ImageRequest{Size: "4096x4096"}
	flowPrice, found, err := SelectedImagePrice(8, "google/gemini-3.1-flash-image", `{"google/gemini-3.1-flash-image":"gemini-3.1-flash-image-square"}`, request)
	if err != nil || !found || flowPrice != 0.30 {
		t.Fatalf("Flow 4K price = %v/%v/%v", flowPrice, found, err)
	}
	grsPrice, found, err := SelectedImagePrice(2, "google/gemini-3.1-flash-image", `{"google/gemini-3.1-flash-image":"nano-banana-2"}`, request)
	if err != nil || !found || grsPrice != 0.12 {
		t.Fatalf("GRSAI fallback price = %v/%v/%v", grsPrice, found, err)
	}
	chatPrice, found, err := SelectedImagePrice(10, "openai/gpt-image-2.6-flare", `{"openai/gpt-image-2.6-flare":"gpt-image-2.6-flare"}`, &dto.ImageRequest{})
	if err != nil || !found || chatPrice != 0.26 {
		t.Fatalf("ChatGPT mapped price = %v/%v/%v", chatPrice, found, err)
	}
}

func TestExplicitImagePreAdmissionFailure(t *testing.T) {
	if !explicitImagePreAdmissionFailure(http.StatusTooManyRequests, []byte(`{"detail":{"execution_outcome":"not_started","failure_code":"image_capacity_exceeded"}}`)) {
		t.Fatal("trusted capacity rejection should permit a second channel")
	}
	for _, body := range []string{
		`{"detail":{"execution_outcome":"unknown","failure_code":"image_capacity_exceeded"}}`,
		`{"detail":{"execution_outcome":"not_started","failure_code":"provider_timeout"}}`,
		`{"error":"image capacity busy"}`,
	} {
		if explicitImagePreAdmissionFailure(http.StatusTooManyRequests, []byte(body)) {
			t.Fatalf("ambiguous failure incorrectly allowed: %s", body)
		}
	}
	if explicitImagePreAdmissionFailure(http.StatusOK, []byte(`{"execution_outcome":"not_started","failure_code":"account_unavailable"}`)) {
		t.Fatal("successful response cannot trigger failover")
	}
}

func TestChatGPTReplacementImageRequestSupported(t *testing.T) {
	for _, request := range []*dto.ImageRequest{
		{}, {OutputFormat: json.RawMessage(`"png"`)},
	} {
		if !ChatGPTReplacementImageRequestSupported(request) {
			t.Fatal("PNG request was excluded from ChatGPT2API")
		}
	}
	for _, request := range []*dto.ImageRequest{
		{OutputFormat: json.RawMessage(`"gif"`)},
		{OutputFormat: json.RawMessage(`"svg"`)},
		{Background: json.RawMessage(`"transparent"`)},
	} {
		if ChatGPTReplacementImageRequestSupported(request) {
			t.Fatal("unsupported output was routed to ChatGPT2API")
		}
	}
}
