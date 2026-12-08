package controller

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
)

func TestKrillChannel86UsesOnlyItsCentralGroup(t *testing.T) {
	base := "http://sub2api-krill:8080"
	channel := &model.Channel{Id: 86, BaseURL: &base}
	if group := krillHealthGroup(channel); group != 10 {
		t.Fatalf("channel 86 mapped to group %d", group)
	}
	unrelated := "https://other.example"
	channel.BaseURL = &unrelated
	if group := krillHealthGroup(channel); group != 0 {
		t.Fatalf("sent health checks to an unrelated endpoint, group %d", group)
	}
}

func TestFetchKrillChannelHealth(t *testing.T) {
	for _, tc := range []struct {
		name string
		code int
		body string
		want string
	}{
		{"available", 200, `{"group_id":8,"state":"available"}`, "available"},
		{"held", 200, `{"group_id":8,"state":"recovery_pending"}`, "recovery_pending"},
		{"no accounts", 200, `{"group_id":8,"state":"unavailable"}`, "unavailable"},
		{"other group", 200, `{"group_id":9,"state":"available"}`, krillHealthUnknown},
		{"missing telemetry", 503, "", krillHealthUnknown},
		{"undecodable", 200, `{} {}`, krillHealthUnknown},
		{"over limit", 200, `{"group_id":8,"state":"available"}` + strings.Repeat(" ", 1024), krillHealthUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != krillHealthPath || r.Header.Get("Authorization") != "Bearer test-key" {
					t.Error("unexpected health request")
				}
				w.WriteHeader(tc.code)
				fmt.Fprint(w, tc.body)
			}))
			defer srv.Close()
			if got := fetchKrillChannelHealth(context.Background(), krillHealthClient, srv.URL, "test-key", 8); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestResolveKrillChannelHealth(t *testing.T) {
	channel := &model.Channel{Status: common.ChannelStatusEnabled}
	for _, tc := range []struct {
		downstream string
		cooldown   service.ChannelCooldownStatus
		want       string
	}{
		{"recovery_pending", service.ChannelCooldownStatus{}, "provider_cooling"},
		{"unavailable", service.ChannelCooldownStatus{}, "degraded"},
		{"unknown", service.ChannelCooldownStatus{}, "unobserved"},
		{"available", service.ChannelCooldownStatus{}, "operational"},
		{"available", service.ChannelCooldownStatus{CoolingDown: true}, "cooling"},
		{"", service.ChannelCooldownStatus{}, "operational"},
	} {
		got, _ := resolveChannelHealthStatus(channel, tc.cooldown, tc.downstream)
		if got != tc.want {
			t.Errorf("downstream %s: got %q, want %q", tc.downstream, got, tc.want)
		}
	}
	channel.Status = common.ChannelStatusManuallyDisabled
	if got, _ := resolveChannelHealthStatus(channel, service.ChannelCooldownStatus{}, "available"); got != "disabled" {
		t.Fatalf("manually disabled channel reported %q", got)
	}
}
