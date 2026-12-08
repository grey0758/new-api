package controller

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

const (
	krillHealthPath    = "/v1/sub2api/channel-health"
	krillHealthUnknown = "unknown"
)

var krillHealthClient = &http.Client{
	Timeout: 1200 * time.Millisecond,
	Transport: &http.Transport{
		IdleConnTimeout:     30 * time.Second,
		MaxIdleConnsPerHost: 2,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func krillHealthGroup(channel *model.Channel) int {
	switch strings.TrimRight(channel.GetBaseURL(), "/") {
	case "http://sub2api-krill:8080", "http://sub2api-krill-green:8080":
	default:
		return 0
	}
	switch channel.Id {
	case 84:
		return 8
	case 85:
		return 9
	case 86:
		return 10
	default:
		return 0
	}
}

func getKrillChannelHealth(ctx context.Context, channels []*model.Channel) map[int]string {
	states := make(map[int]string)
	ids := make([]int, 0, 3)
	for _, channel := range channels {
		if channel.Status == common.ChannelStatusEnabled && krillHealthGroup(channel) != 0 {
			ids = append(ids, channel.Id)
			states[channel.Id] = krillHealthUnknown
		}
	}
	if len(ids) == 0 {
		return states
	}
	ctx, cancel := context.WithTimeout(ctx, krillHealthClient.Timeout)
	defer cancel()
	var routes []model.Channel
	if err := model.DB.WithContext(ctx).Select("id", "key", "base_url", "channel_info", "status").
		Where("id IN ?", ids).Find(&routes).Error; err != nil {
		return states
	}
	results := make([]string, len(routes))
	var reads sync.WaitGroup
	for i, route := range routes {
		group := krillHealthGroup(&route)
		if group == 0 || route.Status != common.ChannelStatusEnabled || route.ChannelInfo.IsMultiKey {
			continue
		}
		reads.Go(func() {
			results[i] = fetchKrillChannelHealth(ctx, krillHealthClient, route.GetBaseURL(), route.Key, group)
		})
	}
	reads.Wait()
	for i, state := range results {
		if state != "" {
			states[routes[i].Id] = state
		}
	}
	return states
}

func fetchKrillChannelHealth(ctx context.Context, client *http.Client, baseURL, key string, group int) string {
	if strings.TrimSpace(key) == "" {
		return krillHealthUnknown
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+krillHealthPath, nil)
	if err != nil {
		return krillHealthUnknown
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := client.Do(req)
	if err != nil {
		return krillHealthUnknown
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return krillHealthUnknown
	}
	var result struct {
		Group int    `json:"group_id"`
		State string `json:"state"`
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1025))
	if err != nil || len(raw) > 1024 || json.Unmarshal(raw, &result) != nil || result.Group != group {
		return krillHealthUnknown
	}
	switch result.State {
	case "available", "recovery_pending", "unavailable":
		return result.State
	default:
		return krillHealthUnknown
	}
}
