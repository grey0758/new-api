package service

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/require"
)

func TestRecordChannelFailureForCooldownLocal(t *testing.T) {
	originalEnabled := common.AutomaticChannelCooldownEnabled
	originalRedisEnabled := common.RedisEnabled
	originalThreshold := common.ChannelCooldownFailureThreshold
	originalWindow := common.ChannelCooldownFailureWindowSeconds
	originalCooldown := common.ChannelCooldownSeconds
	t.Cleanup(func() {
		common.AutomaticChannelCooldownEnabled = originalEnabled
		common.RedisEnabled = originalRedisEnabled
		common.ChannelCooldownFailureThreshold = originalThreshold
		common.ChannelCooldownFailureWindowSeconds = originalWindow
		common.ChannelCooldownSeconds = originalCooldown
		channelCooldownMu.Lock()
		channelCooldownLocal = map[int]channelCooldownEntry{}
		channelCooldownMu.Unlock()
	})

	common.AutomaticChannelCooldownEnabled = true
	common.RedisEnabled = false
	common.ChannelCooldownFailureThreshold = 2
	common.ChannelCooldownFailureWindowSeconds = 60
	common.ChannelCooldownSeconds = 60
	channelError := *types.NewChannelError(9, 1, "test-channel", false, "", true)
	upstreamErr := types.NewOpenAIError(errors.New("upstream failed"), types.ErrorCodeBadResponseStatusCode, http.StatusInternalServerError)

	RecordChannelFailureForCooldown(channelError, upstreamErr)
	require.False(t, IsChannelCoolingDown(9))

	RecordChannelFailureForCooldown(channelError, upstreamErr)
	require.True(t, IsChannelCoolingDown(9))
}

func TestTerminalRecoveryErrorsDoNotRecordChannelFailure(t *testing.T) {
	original := common.AutomaticChannelCooldownEnabled
	common.AutomaticChannelCooldownEnabled = true
	t.Cleanup(func() { common.AutomaticChannelCooldownEnabled = original })
	channel := *types.NewChannelError(68, 1, "bridge", false, "", true)
	for _, code := range []string{"outer_tool_turn_terminated", "bound_account_unavailable"} {
		t.Run(code, func(t *testing.T) {
			err := types.WithOpenAIError(types.OpenAIError{
				Message: "session cannot continue", Type: "invalid_request_error", Code: code,
			}, http.StatusBadRequest)
			require.True(t, IsClientRequestValidationError(err))
			require.False(t, shouldRecordChannelFailureForCooldown(channel, err))
		})
	}
}

func TestSingleActorFailuresDoNotTriggerChannelCooldown(t *testing.T) {
	originalEnabled := common.AutomaticChannelCooldownEnabled
	originalRedisEnabled := common.RedisEnabled
	originalThreshold := common.ChannelCooldownFailureThreshold
	originalWindow := common.ChannelCooldownFailureWindowSeconds
	originalCooldown := common.ChannelCooldownSeconds
	t.Cleanup(func() {
		common.AutomaticChannelCooldownEnabled = originalEnabled
		common.RedisEnabled = originalRedisEnabled
		common.ChannelCooldownFailureThreshold = originalThreshold
		common.ChannelCooldownFailureWindowSeconds = originalWindow
		common.ChannelCooldownSeconds = originalCooldown
		channelCooldownMu.Lock()
		channelCooldownLocal = map[int]channelCooldownEntry{}
		channelCooldownMu.Unlock()
	})

	common.AutomaticChannelCooldownEnabled = true
	common.RedisEnabled = false
	common.ChannelCooldownFailureThreshold = 2
	common.ChannelCooldownFailureWindowSeconds = 60
	common.ChannelCooldownSeconds = 60
	channelError := *types.NewChannelError(33, 1, "shared-channel", false, "", true)
	upstreamErr := types.NewOpenAIError(errors.New("upstream failed"), types.ErrorCodeBadResponseStatusCode, http.StatusInternalServerError)

	RecordChannelFailureForCooldownWithActor(channelError, upstreamErr, "gpt-5.5", 161, 211)
	RecordChannelFailureForCooldownWithActor(channelError, upstreamErr, "gpt-5.5", 161, 211)

	require.False(t, IsChannelCoolingDown(33))
}

func TestMultipleActorFailuresTriggerChannelCooldown(t *testing.T) {
	originalEnabled := common.AutomaticChannelCooldownEnabled
	originalRedisEnabled := common.RedisEnabled
	originalThreshold := common.ChannelCooldownFailureThreshold
	originalWindow := common.ChannelCooldownFailureWindowSeconds
	originalCooldown := common.ChannelCooldownSeconds
	t.Cleanup(func() {
		common.AutomaticChannelCooldownEnabled = originalEnabled
		common.RedisEnabled = originalRedisEnabled
		common.ChannelCooldownFailureThreshold = originalThreshold
		common.ChannelCooldownFailureWindowSeconds = originalWindow
		common.ChannelCooldownSeconds = originalCooldown
		channelCooldownMu.Lock()
		channelCooldownLocal = map[int]channelCooldownEntry{}
		channelCooldownMu.Unlock()
	})

	common.AutomaticChannelCooldownEnabled = true
	common.RedisEnabled = false
	common.ChannelCooldownFailureThreshold = 2
	common.ChannelCooldownFailureWindowSeconds = 60
	common.ChannelCooldownSeconds = 60
	channelError := *types.NewChannelError(34, 1, "shared-channel", false, "", true)
	upstreamErr := types.NewOpenAIError(errors.New("upstream failed"), types.ErrorCodeBadResponseStatusCode, http.StatusInternalServerError)

	RecordChannelFailureForCooldownWithActor(channelError, upstreamErr, "gpt-5.5", 161, 211)
	RecordChannelFailureForCooldownWithActor(channelError, upstreamErr, "gpt-5.5", 266, 340)

	require.True(t, IsChannelCoolingDown(34))
}

func TestClientRequestValidationErrorDoesNotTriggerChannelCooldown(t *testing.T) {
	originalEnabled := common.AutomaticChannelCooldownEnabled
	originalRedisEnabled := common.RedisEnabled
	originalThreshold := common.ChannelCooldownFailureThreshold
	originalWindow := common.ChannelCooldownFailureWindowSeconds
	originalCooldown := common.ChannelCooldownSeconds
	t.Cleanup(func() {
		common.AutomaticChannelCooldownEnabled = originalEnabled
		common.RedisEnabled = originalRedisEnabled
		common.ChannelCooldownFailureThreshold = originalThreshold
		common.ChannelCooldownFailureWindowSeconds = originalWindow
		common.ChannelCooldownSeconds = originalCooldown
		channelCooldownMu.Lock()
		channelCooldownLocal = map[int]channelCooldownEntry{}
		channelCooldownMu.Unlock()
	})

	common.AutomaticChannelCooldownEnabled = true
	common.RedisEnabled = false
	common.ChannelCooldownFailureThreshold = 1
	common.ChannelCooldownFailureWindowSeconds = 60
	common.ChannelCooldownSeconds = 60
	channelError := *types.NewChannelError(35, 1, "shared-channel", false, "", true)
	upstreamErr := types.NewOpenAIError(
		errors.New("Invalid type for 'input[7].arguments': expected an object, but got a string instead."),
		types.ErrorCodeBadResponseStatusCode,
		http.StatusServiceUnavailable,
	)

	require.True(t, IsClientRequestValidationError(upstreamErr))
	RecordChannelFailureForCooldownWithActor(channelError, upstreamErr, "gpt-5.5", 161, 211)
	require.False(t, IsChannelCoolingDown(35))
}

func TestBridgeToolSessionErrorsAreClientValidationErrors(t *testing.T) {
	cases := []struct {
		name    string
		code    string
		message string
	}{
		{name: "duplicate tool output", code: "duplicate_tool_output", message: "Each call_id may have only one tool output"},
		{name: "missing tool output", code: "missing_tool_output", message: "Tool outputs must match every pending call_id exactly once"},
		{name: "invalid tool output", code: "invalid_tool_output", message: "tool output is invalid"},
		{name: "paused session not found", code: "outer_tool_session_not_found", message: "No paused outer-tool session matches this prompt_cache_key"},
		{name: "paused session conflict", code: "outer_tool_session_conflict", message: "An outer-tool session already uses this prompt_cache_key"},
		{name: "cache key required", code: "prompt_cache_key_required", message: "prompt_cache_key is required when tools are declared"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := types.NewErrorWithStatusCode(errors.New(tc.message), types.ErrorCodeBadResponseStatusCode, http.StatusBadRequest)
			err.RelayError = types.OpenAIError{Type: "invalid_request_error", Code: tc.code, Message: tc.message}
			require.True(t, IsClientRequestValidationError(err))
		})
	}
}

func TestBridgeToolSessionErrorsDoNotTriggerChannelCooldown(t *testing.T) {
	originalEnabled := common.AutomaticChannelCooldownEnabled
	originalRedisEnabled := common.RedisEnabled
	originalThreshold := common.ChannelCooldownFailureThreshold
	originalWindow := common.ChannelCooldownFailureWindowSeconds
	originalCooldown := common.ChannelCooldownSeconds
	t.Cleanup(func() {
		common.AutomaticChannelCooldownEnabled = originalEnabled
		common.RedisEnabled = originalRedisEnabled
		common.ChannelCooldownFailureThreshold = originalThreshold
		common.ChannelCooldownFailureWindowSeconds = originalWindow
		common.ChannelCooldownSeconds = originalCooldown
		channelCooldownMu.Lock()
		channelCooldownLocal = map[int]channelCooldownEntry{}
		channelCooldownMu.Unlock()
	})
	common.AutomaticChannelCooldownEnabled = true
	common.RedisEnabled = false
	common.ChannelCooldownFailureThreshold = 1
	common.ChannelCooldownFailureWindowSeconds = 60
	common.ChannelCooldownSeconds = 60
	channelError := *types.NewChannelError(168, 1, "channel-68", false, "", true)
	err := types.NewErrorWithStatusCode(errors.New("Each call_id may have only one tool output"), types.ErrorCodeBadResponseStatusCode, http.StatusBadRequest)
	err.RelayError = types.OpenAIError{Type: "invalid_request_error", Code: "duplicate_tool_output", Message: "Each call_id may have only one tool output"}
	RecordChannelFailureForCooldown(channelError, err)
	require.False(t, IsChannelCoolingDown(channelError.ChannelId))
}

func TestResponsesStreamIncompleteDoesNotTriggerChannelCooldown(t *testing.T) {
	originalEnabled := common.AutomaticChannelCooldownEnabled
	originalRedisEnabled := common.RedisEnabled
	originalThreshold := common.ChannelCooldownFailureThreshold
	originalWindow := common.ChannelCooldownFailureWindowSeconds
	originalCooldown := common.ChannelCooldownSeconds
	t.Cleanup(func() {
		common.AutomaticChannelCooldownEnabled = originalEnabled
		common.RedisEnabled = originalRedisEnabled
		common.ChannelCooldownFailureThreshold = originalThreshold
		common.ChannelCooldownFailureWindowSeconds = originalWindow
		common.ChannelCooldownSeconds = originalCooldown
		channelCooldownMu.Lock()
		channelCooldownLocal = map[int]channelCooldownEntry{}
		channelCooldownMu.Unlock()
	})

	common.AutomaticChannelCooldownEnabled = true
	common.RedisEnabled = false
	common.ChannelCooldownFailureThreshold = 1
	common.ChannelCooldownFailureWindowSeconds = 60
	common.ChannelCooldownSeconds = 60
	channelError := *types.NewChannelError(36, 1, "sse-channel", false, "", true)
	upstreamErr := types.NewOpenAIError(
		errors.New("responses stream closed before response.completed: end=reason=timeout received=0 sent=0"),
		types.ErrorCodeResponsesStreamIncomplete,
		http.StatusServiceUnavailable,
	)

	require.True(t, IsResponsesStreamIncompleteError(upstreamErr))
	RecordChannelFailureForCooldownWithActor(channelError, upstreamErr, "gpt-5.5", 161, 211)
	require.False(t, IsChannelCoolingDown(36))
}

func TestIsChannelCoolingDownLocalExpires(t *testing.T) {
	originalEnabled := common.AutomaticChannelCooldownEnabled
	originalRedisEnabled := common.RedisEnabled
	t.Cleanup(func() {
		common.AutomaticChannelCooldownEnabled = originalEnabled
		common.RedisEnabled = originalRedisEnabled
		channelCooldownMu.Lock()
		channelCooldownLocal = map[int]channelCooldownEntry{}
		channelCooldownMu.Unlock()
	})

	common.AutomaticChannelCooldownEnabled = true
	common.RedisEnabled = false
	channelCooldownMu.Lock()
	channelCooldownLocal[11] = channelCooldownEntry{coolUntil: time.Now().Add(-time.Second)}
	channelCooldownMu.Unlock()

	require.False(t, IsChannelCoolingDown(11))
}

func TestClearChannelCooldownRemovesProbeRequiredEntry(t *testing.T) {
	originalEnabled := common.AutomaticChannelCooldownEnabled
	originalProbeEnabled := common.ChannelCooldownProbeEnabled
	originalRedisEnabled := common.RedisEnabled
	t.Cleanup(func() {
		common.AutomaticChannelCooldownEnabled = originalEnabled
		common.ChannelCooldownProbeEnabled = originalProbeEnabled
		common.RedisEnabled = originalRedisEnabled
		channelCooldownMu.Lock()
		channelCooldownLocal = map[int]channelCooldownEntry{}
		channelCooldownMu.Unlock()
	})

	common.AutomaticChannelCooldownEnabled = true
	common.ChannelCooldownProbeEnabled = true
	common.RedisEnabled = false
	channelCooldownMu.Lock()
	channelCooldownLocal[12] = channelCooldownEntry{
		coolUntil:     time.Now().Add(time.Hour),
		probeRequired: true,
		nextProbeAt:   time.Now(),
	}
	channelCooldownMu.Unlock()

	require.True(t, IsChannelCoolingDown(12))
	ClearChannelCooldown(12)
	require.False(t, IsChannelCoolingDown(12))
}

func TestRecoverChannelCooldownReturnsPreviousStateAndClears(t *testing.T) {
	originalEnabled := common.AutomaticChannelCooldownEnabled
	originalProbeEnabled := common.ChannelCooldownProbeEnabled
	originalRedisEnabled := common.RedisEnabled
	t.Cleanup(func() {
		common.AutomaticChannelCooldownEnabled = originalEnabled
		common.ChannelCooldownProbeEnabled = originalProbeEnabled
		common.RedisEnabled = originalRedisEnabled
		channelCooldownMu.Lock()
		channelCooldownLocal = map[int]channelCooldownEntry{}
		channelCooldownMu.Unlock()
	})

	common.AutomaticChannelCooldownEnabled = true
	common.ChannelCooldownProbeEnabled = true
	common.RedisEnabled = false
	channelCooldownMu.Lock()
	channelCooldownLocal[14] = channelCooldownEntry{
		channelName:   "cooling-channel",
		coolUntil:     time.Now().Add(time.Minute),
		probeRequired: true,
		probeModel:    channelCooldownProbeModel,
		nextProbeAt:   time.Now(),
		lastError:     "probe timeout",
	}
	channelCooldownMu.Unlock()

	status := RecoverChannelCooldown(14)

	require.Equal(t, 14, status.ChannelID)
	require.True(t, status.CoolingDown)
	require.True(t, status.ProbeRequired)
	require.Equal(t, "cooling-channel", status.ChannelName)
	require.False(t, IsChannelCoolingDown(14))
}

func TestApplyChannelCooldownProbeEntryKeepsProbeRequired(t *testing.T) {
	now := time.Now()
	entry := channelCooldownEntry{
		coolUntil: now.Add(5 * time.Minute),
	}
	channelError := *types.NewChannelError(21, 1, "probe-channel", false, "", true)

	entry = applyChannelCooldownProbeEntry(entry, channelError, now)

	require.True(t, entry.probeRequired)
	require.False(t, entry.probing)
	require.Equal(t, "probe-channel", entry.channelName)
	require.Equal(t, channelCooldownProbeModel, entry.probeModel)
	require.Equal(t, now, entry.nextProbeAt)
	require.Equal(t, now, entry.lastFailureAt)
}

func TestChannelCooldownStatusStaysCoolingWhileProbeRequiredAfterTTL(t *testing.T) {
	originalRedisEnabled := common.RedisEnabled
	t.Cleanup(func() {
		common.RedisEnabled = originalRedisEnabled
		channelCooldownMu.Lock()
		channelCooldownLocal = map[int]channelCooldownEntry{}
		channelCooldownMu.Unlock()
	})

	common.RedisEnabled = false
	channelCooldownMu.Lock()
	channelCooldownLocal[22] = channelCooldownEntry{
		coolUntil:     time.Now().Add(-time.Minute),
		probeRequired: true,
		probeModel:    channelCooldownProbeModel,
		nextProbeAt:   time.Now(),
		lastFailureAt: time.Now().Add(-2 * time.Minute),
		channelName:   "ttl-expired-probe-channel",
	}
	channelCooldownMu.Unlock()

	statuses := GetChannelCooldownStatuses([]int{22})
	status := statuses[22]
	require.True(t, status.CoolingDown)
	require.True(t, status.ProbeRequired)
	require.Equal(t, channelCooldownProbeModel, status.ProbeModel)
}

func TestCooldownProbeChunkHasContent(t *testing.T) {
	require.False(t, cooldownProbeChunkHasContent([]byte(`{"choices":[{"delta":{"role":"assistant"}}]}`)))
	require.True(t, cooldownProbeChunkHasContent([]byte(`{"choices":[{"delta":{"content":"你好"}}]}`)))
	require.True(t, cooldownProbeChunkHasContent([]byte(`{"type":"response.output_text.delta","delta":"你"}`)))
	require.False(t, cooldownProbeChunkHasContent([]byte(`{"error":{"message":"bad"}}`)))
}

func TestTransientCredentialCooldownDoesNotTriggerChannelCooldown(t *testing.T) {
	originalEnabled := common.AutomaticChannelCooldownEnabled
	originalRedisEnabled := common.RedisEnabled
	originalThreshold := common.ChannelCooldownFailureThreshold
	originalWindow := common.ChannelCooldownFailureWindowSeconds
	originalCooldown := common.ChannelCooldownSeconds
	t.Cleanup(func() {
		common.AutomaticChannelCooldownEnabled = originalEnabled
		common.RedisEnabled = originalRedisEnabled
		common.ChannelCooldownFailureThreshold = originalThreshold
		common.ChannelCooldownFailureWindowSeconds = originalWindow
		common.ChannelCooldownSeconds = originalCooldown
		channelCooldownMu.Lock()
		channelCooldownLocal = map[int]channelCooldownEntry{}
		channelCooldownMu.Unlock()
	})

	common.AutomaticChannelCooldownEnabled = true
	common.RedisEnabled = false
	common.ChannelCooldownFailureThreshold = 1
	common.ChannelCooldownFailureWindowSeconds = 60
	common.ChannelCooldownSeconds = 60

	channelError := *types.NewChannelError(29, 1, "test-channel", false, "", true)
	upstreamErr := types.NewErrorWithStatusCode(
		errors.New("All credentials for model gpt-5.5 are cooling down via provider codex"),
		types.ErrorCodeBadResponseStatusCode,
		http.StatusTooManyRequests,
	)

	require.True(t, IsTransientCredentialCooldownError(upstreamErr))
	RecordChannelFailureForCooldown(channelError, upstreamErr)
	require.False(t, IsChannelCoolingDown(29))
}

func TestAuthUnavailableDoesNotTriggerChannelCooldown(t *testing.T) {
	originalEnabled := common.AutomaticChannelCooldownEnabled
	originalRedisEnabled := common.RedisEnabled
	originalThreshold := common.ChannelCooldownFailureThreshold
	originalWindow := common.ChannelCooldownFailureWindowSeconds
	originalCooldown := common.ChannelCooldownSeconds
	t.Cleanup(func() {
		common.AutomaticChannelCooldownEnabled = originalEnabled
		common.RedisEnabled = originalRedisEnabled
		common.ChannelCooldownFailureThreshold = originalThreshold
		common.ChannelCooldownFailureWindowSeconds = originalWindow
		common.ChannelCooldownSeconds = originalCooldown
		channelCooldownMu.Lock()
		channelCooldownLocal = map[int]channelCooldownEntry{}
		channelCooldownMu.Unlock()
	})

	common.AutomaticChannelCooldownEnabled = true
	common.RedisEnabled = false
	common.ChannelCooldownFailureThreshold = 1
	common.ChannelCooldownFailureWindowSeconds = 60
	common.ChannelCooldownSeconds = 60

	channelError := *types.NewChannelError(31, 1, "test-channel", false, "", true)
	upstreamErr := types.NewErrorWithStatusCode(
		errors.New("auth_unavailable: no auth available (providers=codex, model=gpt-5.5)"),
		types.ErrorCodeBadResponseStatusCode,
		http.StatusServiceUnavailable,
	)

	require.True(t, IsTransientAuthUnavailableError(upstreamErr))
	RecordChannelFailureForCooldown(channelError, upstreamErr)
	require.False(t, IsChannelCoolingDown(31))
}

func TestTransientProviderCooldownDoesNotTriggerChannelCooldown(t *testing.T) {
	originalEnabled := common.AutomaticChannelCooldownEnabled
	originalRedisEnabled := common.RedisEnabled
	originalThreshold := common.ChannelCooldownFailureThreshold
	originalWindow := common.ChannelCooldownFailureWindowSeconds
	originalCooldown := common.ChannelCooldownSeconds
	t.Cleanup(func() {
		common.AutomaticChannelCooldownEnabled = originalEnabled
		common.RedisEnabled = originalRedisEnabled
		common.ChannelCooldownFailureThreshold = originalThreshold
		common.ChannelCooldownFailureWindowSeconds = originalWindow
		common.ChannelCooldownSeconds = originalCooldown
		channelCooldownMu.Lock()
		channelCooldownLocal = map[int]channelCooldownEntry{}
		channelCooldownMu.Unlock()
	})

	common.AutomaticChannelCooldownEnabled = true
	common.RedisEnabled = false
	common.ChannelCooldownFailureThreshold = 1
	common.ChannelCooldownFailureWindowSeconds = 60
	common.ChannelCooldownSeconds = 60

	channelError := *types.NewChannelError(30, 1, "test-channel", false, "", true)
	upstreamErr := types.NewErrorWithStatusCode(
		errors.New("400: 一分钟30次。冷却20秒"),
		types.ErrorCodeBadResponseStatusCode,
		http.StatusBadRequest,
	)

	require.True(t, IsTransientProviderCooldownError(upstreamErr))
	RecordChannelFailureForCooldown(channelError, upstreamErr)
	require.False(t, IsChannelCoolingDown(30))
}

func TestBridgeRelayIdentityFailuresDoNotTriggerChannelCooldown(t *testing.T) {
	originalEnabled := common.AutomaticChannelCooldownEnabled
	originalRedisEnabled := common.RedisEnabled
	originalThreshold := common.ChannelCooldownFailureThreshold
	originalWindow := common.ChannelCooldownFailureWindowSeconds
	originalCooldown := common.ChannelCooldownSeconds
	t.Cleanup(func() {
		common.AutomaticChannelCooldownEnabled = originalEnabled
		common.RedisEnabled = originalRedisEnabled
		common.ChannelCooldownFailureThreshold = originalThreshold
		common.ChannelCooldownFailureWindowSeconds = originalWindow
		common.ChannelCooldownSeconds = originalCooldown
		channelCooldownMu.Lock()
		channelCooldownLocal = map[int]channelCooldownEntry{}
		channelCooldownMu.Unlock()
	})

	common.AutomaticChannelCooldownEnabled = true
	common.RedisEnabled = false
	common.ChannelCooldownFailureThreshold = 1
	common.ChannelCooldownFailureWindowSeconds = 60
	common.ChannelCooldownSeconds = 300

	cases := []struct {
		name       string
		code       string
		message    string
		statusCode int
	}{
		{name: "bound shard cooldown", code: "relay_shard_cooldown", message: "The bound relay identity is cooling down", statusCode: http.StatusServiceUnavailable},
		{name: "pool unavailable", code: "relay_pool_unavailable", message: "No relay identity is schedulable", statusCode: http.StatusServiceUnavailable},
		{name: "transport failed", code: "us003_transport_failed", message: "us003 SSH transport failed", statusCode: http.StatusBadGateway},
		{name: "transport unavailable", code: "us003_transport_unavailable", message: "us003 SSH transport failed", statusCode: http.StatusBadGateway},
		{name: "codex turn failed", code: "codex_failed", message: "Codex app-server turn failed", statusCode: http.StatusBadGateway},
		{name: "codex turn timeout", code: "codex_timeout", message: "Codex app-server turn timed out", statusCode: http.StatusGatewayTimeout},
	}

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := types.NewErrorWithStatusCode(
				errors.New(tc.message),
				types.ErrorCodeBadResponseStatusCode,
				tc.statusCode,
			)
			err.RelayError = types.OpenAIError{
				Message: tc.message,
				Type:    "upstream_error",
				Code:    tc.code,
			}
			channelError := *types.NewChannelError(130+i, 1, "outer-tools-bridge", false, "", true)

			require.True(t, IsTransientProviderCooldownError(err))
			require.True(t, IsTransientRelayFailoverError(err))
			RecordChannelFailureForCooldown(channelError, err)
			require.False(t, IsChannelCoolingDown(channelError.ChannelId))
		})
	}
}

func TestTooManyRequestsDoesNotTriggerChannelCooldown(t *testing.T) {
	originalEnabled := common.AutomaticChannelCooldownEnabled
	originalRedisEnabled := common.RedisEnabled
	originalThreshold := common.ChannelCooldownFailureThreshold
	originalWindow := common.ChannelCooldownFailureWindowSeconds
	originalCooldown := common.ChannelCooldownSeconds
	t.Cleanup(func() {
		common.AutomaticChannelCooldownEnabled = originalEnabled
		common.RedisEnabled = originalRedisEnabled
		common.ChannelCooldownFailureThreshold = originalThreshold
		common.ChannelCooldownFailureWindowSeconds = originalWindow
		common.ChannelCooldownSeconds = originalCooldown
		channelCooldownMu.Lock()
		channelCooldownLocal = map[int]channelCooldownEntry{}
		channelCooldownMu.Unlock()
	})

	common.AutomaticChannelCooldownEnabled = true
	common.RedisEnabled = false
	common.ChannelCooldownFailureThreshold = 1
	common.ChannelCooldownFailureWindowSeconds = 60
	common.ChannelCooldownSeconds = 60

	channelError := *types.NewChannelError(33, 1, "rate-limited-channel", false, "", true)
	upstreamErr := types.NewErrorWithStatusCode(
		errors.New("bad response status code 429"),
		types.ErrorCodeBadResponseStatusCode,
		http.StatusTooManyRequests,
	)

	require.True(t, IsTransientRelayFailoverError(upstreamErr))
	RecordChannelFailureForCooldown(channelError, upstreamErr)
	require.False(t, IsChannelCoolingDown(33))
	require.False(t, serviceShouldCooldownByStatusCode(http.StatusTooManyRequests))
	require.True(t, serviceShouldCooldownByStatusCode(http.StatusBadGateway))
}

func TestRequestScopedUpstreamRejectionDoesNotTriggerChannelCooldown(t *testing.T) {
	originalEnabled := common.AutomaticChannelCooldownEnabled
	originalRedisEnabled := common.RedisEnabled
	originalThreshold := common.ChannelCooldownFailureThreshold
	originalWindow := common.ChannelCooldownFailureWindowSeconds
	originalCooldown := common.ChannelCooldownSeconds
	t.Cleanup(func() {
		common.AutomaticChannelCooldownEnabled = originalEnabled
		common.RedisEnabled = originalRedisEnabled
		common.ChannelCooldownFailureThreshold = originalThreshold
		common.ChannelCooldownFailureWindowSeconds = originalWindow
		common.ChannelCooldownSeconds = originalCooldown
		channelCooldownMu.Lock()
		channelCooldownLocal = map[int]channelCooldownEntry{}
		channelCooldownMu.Unlock()
	})

	common.AutomaticChannelCooldownEnabled = true
	common.RedisEnabled = false
	common.ChannelCooldownFailureThreshold = 1
	common.ChannelCooldownFailureWindowSeconds = 60
	common.ChannelCooldownSeconds = 60

	cases := []struct {
		name string
		err  *types.NewAPIError
	}{
		{
			name: "cyber policy",
			err: types.NewErrorWithStatusCode(
				errors.New("responses stream error: type=response.failed code=cyber_policy message=This content was flagged for possible cybersecurity risk."),
				types.ErrorCodeBadResponseStatusCode,
				http.StatusServiceUnavailable,
			),
		},
		{
			name: "tool call output state",
			err: types.NewErrorWithStatusCode(
				errors.New("Request failed with status 400: No tool call found for function call output with call_id fc_123."),
				types.ErrorCodeBadResponseStatusCode,
				http.StatusServiceUnavailable,
			),
		},
		{
			name: "grsai policy wording",
			err: types.NewOpenAIError(
				errors.New("We are so sorry, but the prompt may violate our content policies."),
				types.ErrorCodeBadResponseStatusCode,
				http.StatusServiceUnavailable,
			),
		},
	}

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			channelID := 40 + i
			channelError := *types.NewChannelError(channelID, 1, "request-scoped", false, "", true)
			require.True(t, IsTransientRelayFailoverError(tc.err))
			require.True(t, IsRequestScopedUpstreamRejectionError(tc.err))
			RecordChannelFailureForCooldown(channelError, tc.err)
			require.False(t, IsChannelCoolingDown(channelID))
		})
	}
}

func TestGrsaiImagePolicyViolationDoesNotTriggerChannelCooldown(t *testing.T) {
	originalEnabled := common.AutomaticChannelCooldownEnabled
	originalRedisEnabled := common.RedisEnabled
	originalThreshold := common.ChannelCooldownFailureThreshold
	originalWindow := common.ChannelCooldownFailureWindowSeconds
	originalCooldown := common.ChannelCooldownSeconds
	t.Cleanup(func() {
		common.AutomaticChannelCooldownEnabled = originalEnabled
		common.RedisEnabled = originalRedisEnabled
		common.ChannelCooldownFailureThreshold = originalThreshold
		common.ChannelCooldownFailureWindowSeconds = originalWindow
		common.ChannelCooldownSeconds = originalCooldown
		channelCooldownMu.Lock()
		channelCooldownLocal = map[int]channelCooldownEntry{}
		channelCooldownMu.Unlock()
	})

	common.AutomaticChannelCooldownEnabled = true
	common.RedisEnabled = false
	common.ChannelCooldownFailureThreshold = 1
	common.ChannelCooldownFailureWindowSeconds = 60
	common.ChannelCooldownSeconds = 60

	err := types.NewOpenAIError(
		errors.New("Image request rejected by the provider content policy."),
		types.ErrorCodeContentPolicyViolation,
		http.StatusBadRequest,
		types.ErrOptionWithSkipRetry(),
	)
	channelError := *types.NewChannelError(42, 1, "grsai-policy", false, "", true)

	require.True(t, types.IsSkipRetryError(err))
	require.True(t, IsRequestScopedUpstreamRejectionError(err))
	require.False(t, IsTransientRelayFailoverError(err))
	RecordChannelFailureForCooldown(channelError, err)
	require.False(t, IsChannelCoolingDown(channelError.ChannelId))
}

func TestProviderTransientLimitErrorsDoNotTriggerChannelCooldown(t *testing.T) {
	originalEnabled := common.AutomaticChannelCooldownEnabled
	originalRedisEnabled := common.RedisEnabled
	originalThreshold := common.ChannelCooldownFailureThreshold
	originalWindow := common.ChannelCooldownFailureWindowSeconds
	originalCooldown := common.ChannelCooldownSeconds
	t.Cleanup(func() {
		common.AutomaticChannelCooldownEnabled = originalEnabled
		common.RedisEnabled = originalRedisEnabled
		common.ChannelCooldownFailureThreshold = originalThreshold
		common.ChannelCooldownFailureWindowSeconds = originalWindow
		common.ChannelCooldownSeconds = originalCooldown
		channelCooldownMu.Lock()
		channelCooldownLocal = map[int]channelCooldownEntry{}
		channelCooldownMu.Unlock()
	})

	common.AutomaticChannelCooldownEnabled = true
	common.RedisEnabled = false
	common.ChannelCooldownFailureThreshold = 1
	common.ChannelCooldownFailureWindowSeconds = 60
	common.ChannelCooldownSeconds = 60

	cases := []struct {
		name string
		err  *types.NewAPIError
	}{
		{
			name: "account concurrency limit",
			err: types.NewErrorWithStatusCode(
				errors.New("responses stream error: type=response.failed code=rate_limit_exceeded message=Concurrency limit exceeded for account, please retry later"),
				types.ErrorCodeBadResponseStatusCode,
				http.StatusServiceUnavailable,
			),
		},
		{
			name: "billing temporarily unavailable",
			err: types.NewErrorWithStatusCode(
				errors.New("Billing service temporarily unavailable. Please retry later."),
				types.ErrorCodeBadResponseStatusCode,
				http.StatusServiceUnavailable,
			),
		},
	}

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			channelID := 50 + i
			channelError := *types.NewChannelError(channelID, 1, "provider-transient", false, "", true)
			require.True(t, IsTransientRelayFailoverError(tc.err))
			require.True(t, IsTransientProviderCooldownError(tc.err))
			RecordChannelFailureForCooldown(channelError, tc.err)
			require.False(t, IsChannelCoolingDown(channelID))
		})
	}
}

func TestTransientRelayFailoverErrorIncludesQuotaAndCountryRegionHints(t *testing.T) {
	require.True(t, IsTransientRelayFailoverError(types.NewErrorWithStatusCode(
		errors.New("Selected model is at capacity. Please try a different model."),
		types.ErrorCodeBadResponseStatusCode,
		http.StatusBadRequest,
	)))
	require.True(t, IsTransientRelayFailoverError(types.NewErrorWithStatusCode(
		errors.New("400 Bad Request: 号池额度已耗尽正在切换号池，请重试"),
		types.ErrorCodeBadResponseStatusCode,
		http.StatusBadRequest,
	)))
	require.True(t, IsTransientRelayFailoverError(types.NewErrorWithStatusCode(
		errors.New("403 unsupported_country_region_territory"),
		types.ErrorCodeBadResponseStatusCode,
		http.StatusForbidden,
	)))
	require.True(t, IsTransientRelayFailoverError(types.NewErrorWithStatusCode(
		errors.New("Insufficient account balance"),
		types.ErrorCodeBadResponseStatusCode,
		http.StatusForbidden,
	)))
	require.True(t, IsTransientRelayFailoverError(types.NewErrorWithStatusCode(
		errors.New("账号余额不足"),
		types.ErrorCodeBadResponseStatusCode,
		http.StatusForbidden,
	)))
	require.True(t, IsTransientRelayFailoverError(types.NewErrorWithStatusCode(
		errors.New("bad response status code 502"),
		types.ErrorCodeBadResponseStatusCode,
		http.StatusBadGateway,
	)))
	require.True(t, IsTransientRelayFailoverError(types.NewErrorWithStatusCode(
		errors.New("bad response status code 504"),
		types.ErrorCodeBadResponseStatusCode,
		http.StatusGatewayTimeout,
	)))
	require.True(t, IsTransientRelayFailoverError(types.NewErrorWithStatusCode(
		errors.New("responses stream closed before response.completed"),
		types.ErrorCodeResponsesStreamIncomplete,
		http.StatusServiceUnavailable,
	)))
	require.True(t, IsTransientRelayFailoverError(types.NewErrorWithStatusCode(
		errors.New("model too slow, please try again later"),
		types.ErrorCodeBadResponseStatusCode,
		http.StatusBadRequest,
	)))
	require.True(t, IsTransientRelayFailoverError(types.NewErrorWithStatusCode(
		errors.New("Upstream request failed"),
		types.ErrorCodeBadResponseStatusCode,
		http.StatusBadRequest,
	)))
	require.True(t, IsTransientRelayFailoverError(types.NewErrorWithStatusCode(
		errors.New("upstream returned error"),
		types.ErrorCodeBadResponseStatusCode,
		http.StatusBadRequest,
	)))
	require.True(t, IsTransientRelayFailoverError(types.NewErrorWithStatusCode(
		errors.New("Service temporarily unavailable"),
		types.ErrorCodeBadResponseStatusCode,
		http.StatusBadRequest,
	)))
	require.False(t, IsTransientRelayFailoverError(types.NewErrorWithStatusCode(
		errors.New("invalid request body"),
		types.ErrorCodeInvalidRequest,
		http.StatusBadRequest,
		types.ErrOptionWithSkipRetry(),
	)))
}

func TestTransientSlowUpstreamBadRequestTriggersChannelCooldown(t *testing.T) {
	originalEnabled := common.AutomaticChannelCooldownEnabled
	originalRedisEnabled := common.RedisEnabled
	originalThreshold := common.ChannelCooldownFailureThreshold
	originalWindow := common.ChannelCooldownFailureWindowSeconds
	originalCooldown := common.ChannelCooldownSeconds
	t.Cleanup(func() {
		common.AutomaticChannelCooldownEnabled = originalEnabled
		common.RedisEnabled = originalRedisEnabled
		common.ChannelCooldownFailureThreshold = originalThreshold
		common.ChannelCooldownFailureWindowSeconds = originalWindow
		common.ChannelCooldownSeconds = originalCooldown
		channelCooldownMu.Lock()
		channelCooldownLocal = map[int]channelCooldownEntry{}
		channelCooldownMu.Unlock()
	})

	common.AutomaticChannelCooldownEnabled = true
	common.RedisEnabled = false
	common.ChannelCooldownFailureThreshold = 1
	common.ChannelCooldownFailureWindowSeconds = 60
	common.ChannelCooldownSeconds = 60

	channelError := *types.NewChannelError(32, 1, "slow-upstream", false, "", true)
	upstreamErr := types.NewErrorWithStatusCode(
		errors.New("model too slow, please try again later"),
		types.ErrorCodeBadResponseStatusCode,
		http.StatusBadRequest,
	)

	RecordChannelFailureForCooldown(channelError, upstreamErr)
	require.True(t, IsChannelCoolingDown(32))
}

func TestChannelActiveProbeEligibility(t *testing.T) {
	eligible, mode := ChannelActiveProbeEligibility(&model.Channel{
		Name:   "api.example.com-plus-0.069",
		Status: common.ChannelStatusEnabled,
		Type:   constant.ChannelTypeOpenAI,
	})
	require.True(t, eligible)
	require.Equal(t, "rate_suffix", mode)

	eligible, mode = ChannelActiveProbeEligibility(&model.Channel{
		Name:   "api.example.com-plus",
		Status: common.ChannelStatusEnabled,
		Type:   constant.ChannelTypeOpenAI,
	})
	require.False(t, eligible)
	require.Empty(t, mode)

	eligible, mode = ChannelActiveProbeEligibility(&model.Channel{
		Name:      "api.example.com-plus",
		Status:    common.ChannelStatusEnabled,
		Type:      constant.ChannelTypeOpenAI,
		OtherInfo: `{"active_probe_enabled":true}`,
	})
	require.True(t, eligible)
	require.Equal(t, "manual", mode)

	eligible, mode = ChannelActiveProbeEligibility(&model.Channel{
		Name:   "api.example.com-plus-0.a",
		Status: common.ChannelStatusEnabled,
		Type:   constant.ChannelTypeOpenAI,
	})
	require.False(t, eligible)
	require.Empty(t, mode)

	eligible, mode = ChannelActiveProbeEligibility(&model.Channel{
		Name:   "api.example.com-plus-0.069",
		Status: common.ChannelStatusManuallyDisabled,
		Type:   constant.ChannelTypeOpenAI,
	})
	require.False(t, eligible)
	require.Empty(t, mode)
}

func TestResolveCooldownProbeModelAlwaysUsesLatestSol(t *testing.T) {
	testModel := "gpt-5.6-sol"
	modelMapping := `{"gpt-5.5":"legacy-provider-model"}`
	channel := &model.Channel{
		TestModel:    &testModel,
		Models:       "gpt-5.5,gpt-5.6-sol,gpt-6.1-sol",
		ModelMapping: &modelMapping,
	}

	for _, failedModel := range []string{"", "gpt-5.5", "gpt-5.6-sol", "gpt-6-astra"} {
		require.Equal(t, "gpt-6.1-sol", resolveCooldownProbeModel(channel, failedModel))
	}
	modelMapping = `{"gpt-5.6-sol":"old-provider-model","gpt-6.1-sol":"upstream-gpt-6.1-sol"}`
	require.Equal(t, "upstream-gpt-6.1-sol", resolveCooldownProbeModel(channel, "gpt-5.5"))
}

func TestProbeOpenAIResponsesStreamUsesResponsesEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, ChannelCooldownProbeEndpoint, r.URL.Path)
		require.Equal(t, "Bearer test-key", r.Header.Get("Authorization"))
		require.Equal(t, "probe-value", r.Header.Get("X-Probe-Test"))

		payload := map[string]interface{}{}
		require.NoError(t, common.DecodeJson(r.Body, &payload))
		require.Equal(t, "gpt-6.1-sol", payload["model"])
		require.Equal(t, true, payload["stream"])
		require.Equal(t, float64(16), payload["max_output_tokens"])
		require.Contains(t, payload, "input")
		require.NotContains(t, payload, "messages")
		require.NotContains(t, payload, "max_tokens")

		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\"}}\n\n"))
		_, _ = w.Write([]byte("data: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\n"))
	}))
	defer server.Close()

	baseURL := server.URL
	headerOverride := `{"X-Probe-Test":"probe-value"}`
	channel := &model.Channel{
		Key:            "test-key",
		BaseURL:        &baseURL,
		HeaderOverride: &headerOverride,
	}

	require.NoError(t, probeOpenAIResponsesStream(channel, "gpt-6.1-sol", time.Second))
}

func TestCooldownProbeChunkHasResponsesContent(t *testing.T) {
	require.False(t, cooldownProbeChunkHasContent([]byte(`{"type":"response.created","response":{"id":"resp_1"}}`)))
	require.True(t, cooldownProbeChunkHasContent([]byte(`{"type":"response.output_text.delta","delta":"ok"}`)))
}

func TestOptInStudioMediaCooldown(t *testing.T) {
	previous, enabled, redis, threshold, seconds, probe := studioMediaChannelID, common.AutomaticChannelCooldownEnabled, common.RedisEnabled, common.ChannelCooldownFailureThreshold, common.ChannelCooldownSeconds, common.ChannelCooldownProbeEnabled
	t.Cleanup(func() {
		ClearChannelCooldown(33)
		ClearChannelCooldown(34)
		studioMediaChannelID, common.AutomaticChannelCooldownEnabled, common.RedisEnabled, common.ChannelCooldownFailureThreshold, common.ChannelCooldownSeconds, common.ChannelCooldownProbeEnabled = previous, enabled, redis, threshold, seconds, probe
	})
	studioMediaChannelID, common.AutomaticChannelCooldownEnabled, common.RedisEnabled, common.ChannelCooldownFailureThreshold, common.ChannelCooldownSeconds, common.ChannelCooldownProbeEnabled = 33, true, false, 3, 300, false
	image, otherImage, omni := "gpt-image-2.5", "openai/gpt-image-2.6-flare", "google/gemini-omni-1.2-flash"
	fail := func(id int, name string, status int, actor int) {
		ch := *types.NewChannelError(id, 1, "test-media", false, "", false)
		up := types.NewOpenAIError(errors.New("upstream failed"), types.ErrorCodeBadResponseStatusCode, status)
		RecordChannelFailureForCooldownWithActor(ch, up, name, actor, actor)
	}
	for i := 0; i < 3; i++ {
		fail(33, image, 502, 1)
	}
	require.False(t, IsChannelCoolingDownForModel(33, image))
	fail(33, omni, 502, 2)
	require.False(t, IsChannelCoolingDownForModel(33, image))
	fail(33, image, 502, 2)
	require.True(t, IsChannelCoolingDownForModel(33, image))
	require.False(t, IsChannelCoolingDownForModel(33, otherImage))
	require.False(t, IsChannelCoolingDownForModel(33, omni))
	require.False(t, IsChannelCoolingDown(33))
	require.LessOrEqual(t, time.Until(mediaCooldownLocal[image][33].coolUntil), 30*time.Second)
	require.NotEqual(t, scopedCooldownKey(channelCooldownKey(33), omni), scopedCooldownKey(channelCooldownKey(33), image))
	e := mediaCooldownLocal[image][33]
	e.coolUntil = time.Now().Add(-time.Second)
	mediaCooldownLocal[image][33] = e
	require.False(t, IsChannelCoolingDownForModel(33, image))
	for i := 1; i <= 3; i++ {
		fail(33, omni, 503, i)
	}
	require.False(t, IsChannelCoolingDownForModel(33, image))
	require.True(t, IsChannelCoolingDownForModel(33, omni))
	ClearChannelCooldown(33)
	require.False(t, IsChannelCoolingDownForModel(33, omni))
	for i := 1; i <= 3; i++ {
		fail(33, image, 401, i)
		fail(34, image, 502, i)
	}
	require.True(t, IsChannelCoolingDownForModel(33, omni))
	require.True(t, IsChannelCoolingDownForModel(34, omni))
}
