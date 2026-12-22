package controller

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

func TestStudioPlanningErrors(t *testing.T) {
	busy := types.WithOpenAIError(types.OpenAIError{Code: "server_busy", Message: "private provider detail"}, 503)
	implicit := types.WithOpenAIError(types.OpenAIError{Message: "Upstream service temporarily unavailable"}, 503)
	ambiguous := types.WithOpenAIError(types.OpenAIError{Code: "bad_response_status_code", Message: "Service temporarily unavailable"}, 503)
	timeout := types.WithOpenAIError(types.OpenAIError{Code: "bad_response_status_code"}, 504)
	reselect := types.NewError(errNoAvailableRelayChannel, types.ErrorCodeGetChannelFailed)
	unrelated := types.NewError(errors.New("other"), types.ErrorCodeGetChannelFailed)
	for _, tc := range []struct {
		name     string
		attempts []*types.NewAPIError
		final    *types.NewAPIError
		status   int
		code     types.ErrorCode
	}{
		{"explicit", []*types.NewAPIError{busy}, busy, 503, "server_busy"},
		{"exhausted", []*types.NewAPIError{busy, implicit}, reselect, 503, "server_busy"},
		{"mixed timeouts", []*types.NewAPIError{busy, timeout, implicit}, reselect, 504, "studio_planning_timeout"},
		{"timeout last", []*types.NewAPIError{busy, timeout}, timeout, 504, "studio_planning_timeout"},
		{"ambiguous first", []*types.NewAPIError{ambiguous, busy}, reselect, 0, ""},
		{"ambiguous last", []*types.NewAPIError{busy, ambiguous}, ambiguous, 0, ""},
		{"unrelated internal failure", []*types.NewAPIError{busy}, unrelated, 0, ""},
		{"no attempts", nil, reselect, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
			s := studioPlanningFailures{enabled: true}
			for _, failure := range tc.attempts {
				s.record(failure)
			}
			out := s.publicError(c, tc.final)
			if tc.status == 0 {
				if out != nil {
					t.Fatal("unexpected classification")
				}
				return
			}
			if out == nil || out.StatusCode != tc.status || out.GetErrorCode() != tc.code || strings.Contains(out.Error(), "private") {
				t.Fatal("incorrect public classification")
			}
			s.enabled = false
			if s.publicError(c, tc.final) != nil {
				t.Fatal("unrelated group changed")
			}
			s.enabled = true
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			original := c.Request
			c.Request = original.WithContext(ctx)
			if s.publicError(c, tc.final) != nil {
				t.Fatal("client canceled")
			}
			c.Request = original
			c.Writer.WriteHeaderNow()
			if s.publicError(c, tc.final) != nil {
				t.Fatal("stream already started")
			}
		})
	}
}
