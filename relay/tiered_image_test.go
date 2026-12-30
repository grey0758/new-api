package relay

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/dto"
	rc "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestTieredImageReceipts(t *testing.T) {
	before := system_setting.ServerAddress
	defer func() { system_setting.ServerAddress = before }()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/images/generations", nil)
	info := &rc.RelayInfo{OriginModelName: "gpt-image-2", ChannelMeta: &rc.ChannelMeta{ChannelId: 11, ChannelBaseUrl: "https://chatgpt2api.opencodex.uk"}}
	req := &dto.ImageRequest{}
	system_setting.ServerAddress = "https://other.invalid"
	require.False(t, trustedImageReceipt(c, info, req))
	info.ChannelId = 10
	require.True(t, trustedImageReceipt(c, info, req))
	system_setting.ServerAddress = "https://video.opencodex.uk"
	require.False(t, trustedImageReceipt(c, info, req))
	info.ChannelId = 11
	require.True(t, trustedImageReceipt(c, info, req))
	for _, r := range []struct {
		status int
		body   string
		ok     bool
	}{
		{503, `{"execution_outcome":"not_started","failure_code":"account_unavailable"}`, true},
		{429, `{"detail":{"execution_outcome":"not_started","failure_code":"image_capacity_exceeded"}}`, true},
		{503, `{"detail":{"execution_outcome":"not_started","failure_code":"image_account_pool_unavailable"}}`, true},
		{503, `{"execution_outcome":"unknown","detail":{"execution_outcome":"not_started","failure_code":"account_unavailable"}}`, false},
		{503, `{"execution_outcome":"submitted","failure_code":"account_unavailable"}`, false},
		{429, `{"execution_outcome":"not_started","failure_code":"policy"}`, false},
		{429, `{"message":"busy"}`, false},
		{502, `{"execution_outcome":"not_started","failure_code":"account_unavailable"}`, false},
		{524, "", false},
	} {
		require.Equal(t, r.ok, explicitImagePreAdmissionFailure(r.status, []byte(r.body)))
	}
	info.ChannelBaseUrl += ".invalid"
	require.False(t, trustedImageReceipt(c, info, req))
	info.ChannelBaseUrl = "https://chatgpt2api.opencodex.uk"
	info.RetryIndex = 1
	require.False(t, trustedImageReceipt(c, info, req))
	info.RetryIndex = 0
	n := uint(2)
	require.False(t, trustedImageReceipt(c, info, &dto.ImageRequest{N: &n}))
	c.Set("specific_channel_id", 11)
	require.False(t, trustedImageReceipt(c, info, req))
	_, found, err := SelectedImagePrice(2, "gpt-image-2-2k", `{"gpt-image-2-2k":"gpt-image-2-vip"}`, req)
	require.NoError(t, err)
	require.False(t, found)
}
func TestTieredImageMapping(t *testing.T) {
	for _, r := range []struct{ public, size, quality, tier, backup, pixels string }{
		{"gpt-image-2-2k", "", "", "2k", "gpt-image-2-vip", "2048x2048"},
		{"cg2a-gpt-image-2-4k", "1024x1024", "", "4k", "gpt-image-2-vip", "2880x2880"},
		{"gpt-image-2-vip", "16:9", "4k", "4k", "gpt-image-2-vip", "3840x2160"},
		{"gpt-image-2.5", "2048x1152", "", "2k", "gpt-image-2-vip", "2048x1152"},
		{"cg2a-gpt-image-2.6-flare", "9:16", "2K", "2k", "gpt-image-2.6-flare", "1152x2048"},
		{"image-2", "4k", "", "4k", "gpt-image-2-vip", "2880x2880"},
		{"gpt-image-2.5-sunburst", "3840x2160", "high", "4k", "gpt-image-2.5-sunburst", "3840x2160"},
	} {
		src := dto.ImageRequest{Model: r.public, Size: r.size, Quality: r.quality}
		info := &rc.RelayInfo{OriginModelName: r.public, ChannelMeta: &rc.ChannelMeta{ChannelId: 11}}
		a := src
		a.Model = "gpt-image-2"
		require.NoError(t, selectTieredImage(info, &src, &a))
		require.Equal(t, "gpt-image-2-"+r.tier, a.Model)
		b := src
		b.Model = r.backup
		if r.public == "image-2" || r.public == "gpt-image-2.5" {
			b.Model = "gpt-image-2"
		}
		info.ChannelId = 2
		require.NoError(t, selectTieredImage(info, &src, &b))
		require.Equal(t, r.backup, b.Model)
		require.Equal(t, r.pixels, b.Size)
		require.Equal(t, r.quality, b.Quality)
		require.Equal(t, r.public, info.OriginModelName)
	}
	for _, size := range []string{"4K", "3840x2160"} {
		_, _, err := imageTier(&dto.ImageRequest{Size: size}, "gpt-image-2-2k")
		require.Error(t, err)
	}
	var src dto.ImageRequest
	require.NoError(t, src.UnmarshalJSON([]byte(`{"size":"16:9","resolution":"4k"}`)))
	tier, size, err := imageTier(&src, "gpt-image-2.5-flare")
	require.NoError(t, err)
	require.Equal(t, "4k", tier)
	require.Equal(t, "16:9", size)
}

func TestTieredImagePublicModels(t *testing.T) {
	old := system_setting.ServerAddress
	defer func() { system_setting.ServerAddress = old }()
	for _, site := range []struct {
		address string
		channel int
	}{{"https://video.opencodex.uk", 11}, {"https://video.open-codex.com", 10}} {
		system_setting.ServerAddress = site.address
		req := &dto.ImageRequest{}
		info := &rc.RelayInfo{OriginModelName: "openai/gpt-image-2.6-flare", ChannelMeta: &rc.ChannelMeta{ChannelId: site.channel, ChannelBaseUrl: "https://chatgpt2api.opencodex.uk"}}
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/v1/images/generations", nil)
		require.True(t, trustedImageReceipt(c, info, req))
		info.RetryIndex = 1
		require.False(t, trustedImageReceipt(c, info, req))
		for _, tc := range []struct{ input, front, backup string }{
			{"4K", "4096x4096", "2880x2880"}, {"2880x2880", "4096x4096", "2880x2880"},
			{"2048x1360", "2048x1365", "2048x1360"}, {"2448x3264", "3072x4096", "2448x3264"},
			{"2K", "2048x2048", "2048x2048"}, {"3840x2160", "3840x2160", "3840x2160"},
			{"2560x3200", "", "2560x3200"}, {"970x600", "970x600", "970x600"},
		} {
			req.Size = tc.input
			first, second, e := standardImageDimensions(req, info.OriginModelName)
			require.NoError(t, e)
			require.Equal(t, tc.front, first)
			require.Equal(t, tc.backup, second)
			require.Equal(t, first != "", TieredImageChannelSupported(site.channel, info.OriginModelName, req))
		}
		req.Size = "4K"
		_, _, e := standardImageDimensions(req, "openai/gpt-image-2")
		require.Error(t, e)
	}
}
