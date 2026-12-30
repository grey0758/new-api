package system_setting

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestPublicImageCatalog(t *testing.T) {
	old := ServerAddress
	defer func() { ServerAddress = old }()
	ids := []string{"image-2", "gpt-image-2.5", "cg2a-gpt-image-2", "another"}
	full := append(append([]string{}, ids...), "openai/gpt-image-2", "openai/gpt-image-2.5-flare", "openai/gpt-image-2.5-sunburst", "openai/gpt-image-2.6-flare", "openai/gpt-image-2.6-sunburst")
	id := func(s string) string { return s }
	ServerAddress = "https://other.invalid"
	require.Equal(t, full, PublicImageCatalog(full, id))
	ServerAddress = "https://video.open-codex.com"
	require.Equal(t, ids, PublicImageCatalog(ids, id))
	require.Equal(t, full[3:], PublicImageCatalog(full, id))
	require.Len(t, full, 9)
}
