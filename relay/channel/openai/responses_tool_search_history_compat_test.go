package openai

import (
	"io"
	"strings"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const failedSearch = `{"type":"tool_search_call","id":"ts_bad","call_id":"call_bad","execution":"client","arguments":"find operator"}`
const failedSearchOutput = `{"type":"function_call_output","call_id":"","output":"failed to parse tool_search arguments: invalid type: string"}`
const completedTool = `{"type":"function_call","call_id":"call_done","name":"exec","arguments":"{\"cmd\":\"true\"}"},{"type":"function_call_output","call_id":"call_done","output":"completed work"}`

func centralSearchInfo() *relaycommon.RelayInfo {
	info := krillHistoryInfo()
	info.ChannelMeta.ChannelId = 86
	info.ChannelMeta.ChannelBaseUrl = "http://sub2api-krill:8080"
	return info
}

func TestCentralKrillRepairOnlyUnexecutedSearchPair(t *testing.T) {
	raw := `{"store":false,"input":[` + completedTool + `,` + failedSearch + `,` + failedSearchOutput + `,{"role":"user","content":"continue"}]}`
	prepared, err := PrepareResponsesHistoryBody(centralSearchInfo(), strings.NewReader(raw))
	require.NoError(t, err)
	got, err := io.ReadAll(prepared)
	require.NoError(t, err)
	want := `{"store":false,"input":[` + completedTool + `,{"role":"user","content":"continue"}]}`
	require.JSONEq(t, want, string(got))
	require.Equal(t, "completed work", gjson.GetBytes(got, "input.1.output").String())
	again, err := normalizeCentralKrillToolSearchHistory(got)
	require.NoError(t, err)
	require.Equal(t, got, again)
}

func TestCentralKrillRejectsAmbiguousToolSearchHistory(t *testing.T) {
	for name, history := range map[string]string{
		"no_parser_output":  failedSearch,
		"other_output":      failedSearch + `,{"type":"function_call_output","call_id":"","output":"real result"}`,
		"other_call_result": failedSearch + `,` + failedSearchOutput + `,{"type":"tool_search_output","call_id":"call_bad","execution":"client","tools":[]}`,
		"orphan_error":      failedSearchOutput,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := normalizeCentralKrillToolSearchHistory([]byte(`{"store":false,"input":[` + history + `]}`))
			require.ErrorIs(t, err, ErrMalformedToolSearchHistory)
		})
	}
}

func TestCentralKrillSearchRecoveryScope(t *testing.T) {
	raw := `{"store":false,"input":[` + failedSearch + `,` + failedSearchOutput + `]}`
	for _, tc := range []struct {
		name string
		base string
		id   int
	}{
		{"channel_85", "http://sub2api-krill:8080", 85},
		{"other_channel", "http://sub2api-krill:8080", 84},
		{"other_host", "https://api.openai.com/v1", 86},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := centralSearchInfo()
			info.ChannelMeta.ChannelId, info.ChannelMeta.ChannelBaseUrl = tc.id, tc.base
			reader := strings.NewReader(raw)
			got, err := PrepareResponsesHistoryBody(info, reader)
			require.NoError(t, err)
			if tc.name == "channel_85" {
				out, err := io.ReadAll(got)
				require.NoError(t, err)
				require.JSONEq(t, `{"store":false,"input":[]}`, string(out))
			} else {
				require.Same(t, reader, got)
			}
		})
	}
	for _, linked := range []string{`{"store":true,"input":[`, `{"store":false,"previous_response_id":"resp_1","input":[`} {
		got, err := normalizeCentralKrillToolSearchHistory([]byte(linked + failedSearch + `,` + failedSearchOutput + `]}`))
		require.NoError(t, err)
		require.Contains(t, string(got), failedSearch)
	}
}
