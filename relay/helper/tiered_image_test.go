package helper

import (
	"bytes"
	"mime/multipart"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestTieredImageEdit(t *testing.T) {
	prev := system_setting.ServerAddress
	defer func() { system_setting.ServerAddress = prev }()
	system_setting.ServerAddress = "https://video.opencodex.uk"
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range map[string]string{"model": "cg2a-gpt-image-2.6-sunburst", "resolution": "4K", "aspect_ratio": "16:9"} {
		require.NoError(t, w.WriteField(k, v))
	}
	require.NoError(t, w.Close())
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/images/edits", &buf)
	c.Request.Header.Set("Content-Type", w.FormDataContentType())
	r, err := GetAndValidOpenAIImageRequest(c, constant.RelayModeImagesEdits)
	require.NoError(t, err)
	require.Equal(t, `"4K"`, string(r.Extra["resolution"]))
	require.Equal(t, `"16:9"`, string(r.Extra["aspect_ratio"]))
	require.False(t, TieredGPTImage("nano-banana-2"))
	require.False(t, TieredGPTImage("gpt-image-2.6"))
	require.False(t, TieredGPTImage("cg2a-image-2"))
	for _, m := range []string{"gpt-image-2", "gpt-image-2.5-flare", "gpt-image-2.5-sunburst", "gpt-image-2.6-flare", "gpt-image-2.6-sunburst"} {
		require.True(t, TieredGPTImage("openai/"+m))
	}
	require.False(t, TieredGPTImage("openai/gpt-image-2.5"))
	require.False(t, TieredGPTImage("openai/gpt-image-2-4k"))
}
