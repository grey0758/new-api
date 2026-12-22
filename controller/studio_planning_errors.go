package controller

import (
	"errors"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

// Keep the original attempt errors for health monitoring and settlements.
// Only a chain of explicit capacity refusals can authorize a fresh POST.
type studioPlanningFailures struct {
	enabled, seen, uncertain, timeout bool
	last                              *types.NewAPIError
}

func (s *studioPlanningFailures) record(err *types.NewAPIError) {
	if !s.enabled || err == nil {
		return
	}
	s.seen, s.last = true, err
	if err.StatusCode == http.StatusServiceUnavailable {
		switch err.GetErrorCode() {
		case "server_busy":
			return
		case "unknown_error":
			// Some upstream adapters omit the machine-readable busy code.
			switch strings.ToLower(strings.TrimSpace(err.Error())) {
			case "upstream service temporarily unavailable", "service temporarily unavailable":
				return
			}
		}
	}
	s.uncertain = true
	switch err.StatusCode {
	case http.StatusRequestTimeout, http.StatusGatewayTimeout, 524:
		s.timeout = true
	}
}

func (s *studioPlanningFailures) publicError(c *gin.Context, final *types.NewAPIError) *types.NewAPIError {
	if !s.enabled || !s.seen || final == nil || c.Writer.Written() || c.Request.Context().Err() != nil {
		return nil
	}
	exhausted := final.GetErrorCode() == types.ErrorCodeGetChannelFailed &&
		(errors.Is(final, errNoAvailableRelayChannel) || errors.Is(final, model.ErrNoUntriedChannel))
	if final != s.last && !exhausted || final.StatusCode < 500 {
		return nil
	}
	if s.timeout {
		return types.WithOpenAIError(types.OpenAIError{
			Type: "server_error", Code: "studio_planning_timeout", Message: "Planning response timed out. Check task status before resubmitting.",
		}, http.StatusGatewayTimeout, types.ErrOptionWithSkipRetry())
	}
	if s.uncertain {
		return nil
	}
	return types.WithOpenAIError(types.OpenAIError{
		Type: "server_error", Code: "server_busy", Message: "Planning service temporarily unavailable",
	}, http.StatusServiceUnavailable, types.ErrOptionWithSkipRetry())
}
