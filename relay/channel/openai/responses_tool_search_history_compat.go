package openai

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

var ErrMalformedToolSearchHistory = errors.New("malformed tool_search history")

// The central Krill channels used by the UK site share this private address.
// Keep the recovery scoped to their stateless Responses traffic.
func usesCentralKrillToolSearchCompatibility(info *relaycommon.RelayInfo) bool {
	if info == nil || info.ChannelMeta == nil || info.RelayMode != relayconstant.RelayModeResponses {
		return false
	}
	if info.ChannelId != 85 && info.ChannelId != 86 {
		return false
	}
	u, err := url.Parse(info.ChannelBaseUrl)
	return err == nil && u.Scheme == "http" && u.Host == "sub2api-krill:8080" &&
		u.User == nil && u.RawQuery == "" && u.Fragment == "" && (u.Path == "" || u.Path == "/")
}

// A Codex tool_search parser failure can persist an unexecuted call followed
// by a function output with an empty call_id. The exact adjacent pair is safe
// to omit from a stateless outbound request: neither item represents work that
// ran. All other calls and outputs, including real tool results, are retained.
func normalizeCentralKrillToolSearchHistory(raw []byte) ([]byte, error) {
	if !gjson.ValidBytes(raw) {
		return nil, fmt.Errorf("invalid Responses JSON body")
	}
	root := gjson.ParseBytes(raw)
	if !root.IsObject() || root.Get("store").Type != gjson.False {
		return raw, nil
	}
	for _, key := range []string{"previous_response_id", "conversation"} {
		value := root.Get(key)
		if value.Exists() && value.Type != gjson.Null {
			return raw, nil
		}
	}
	input := root.Get("input")
	if !input.IsArray() {
		return raw, nil
	}
	items := input.Array()
	var pairs []int
	for i := 0; i < len(items); i++ {
		item := items[i]
		if item.Get("type").String() != "tool_search_call" || item.Get("execution").String() != "client" || item.Get("arguments").Type != gjson.String {
			continue
		}
		callID := item.Get("call_id").String()
		if callID == "" || i+1 >= len(items) || !isUnexecutedToolSearchError(items[i+1]) {
			return nil, ErrMalformedToolSearchHistory
		}
		id := item.Get("id").String()
		for j, other := range items {
			if j == i || j == i+1 {
				continue
			}
			if other.Get("call_id").String() == callID || (id != "" && (other.Get("id").String() == id || other.Get("type").String() == "item_reference" && other.Get("id").String() == id)) {
				return nil, ErrMalformedToolSearchHistory
			}
		}
		pairs = append(pairs, i)
		i++
	}
	for i, item := range items {
		if !isUnexecutedToolSearchError(item) {
			continue
		}
		paired := false
		for _, pair := range pairs {
			if i == pair+1 {
				paired = true
				break
			}
		}
		if !paired {
			return nil, ErrMalformedToolSearchHistory
		}
	}
	for i := len(pairs) - 1; i >= 0; i-- {
		index := pairs[i]
		var err error
		raw, err = sjson.DeleteBytes(raw, "input."+strconv.Itoa(index+1))
		if err != nil {
			return nil, err
		}
		raw, err = sjson.DeleteBytes(raw, "input."+strconv.Itoa(index))
		if err != nil {
			return nil, err
		}
	}
	return raw, nil
}

func isUnexecutedToolSearchError(item gjson.Result) bool {
	if item.Get("type").String() != "function_call_output" || item.Get("call_id").String() != "" {
		return false
	}
	output := item.Get("output")
	return output.Type == gjson.String && strings.HasPrefix(output.Str, "failed to parse tool_search arguments:")
}
