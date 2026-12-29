package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// GroupVideoReadPolicy narrows access to video analysis. It never grants
// access on its own. A nil rate follows normal billing; zero is deliberate.
type GroupVideoReadPolicy struct {
	Enabled        bool     `json:"enabled"`
	RateMultiplier *float64 `json:"rate_multiplier"`
	Revision       int64    `json:"revision"`
}

func GroupVideoReadSettingKey(id int64) string {
	return "quya_group_video_read:" + strconv.FormatInt(id, 10)
}

func (p GroupVideoReadPolicy) valid() bool {
	r := p.RateMultiplier
	return p.Revision >= 0 && p.Revision < 1<<53 && (r == nil ||
		(*r >= 0 && *r <= 10000 && math.Round(*r*1e4)/1e4 == *r))
}

// An omitted field must not reset billing or silently enable a group.
func (p *GroupVideoReadPolicy) UnmarshalJSON(data []byte) error {
	var in struct {
		Enabled  *bool           `json:"enabled"`
		Rate     json.RawMessage `json:"rate_multiplier"`
		Revision *int64          `json:"revision"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return err
	}
	var rate *float64
	if in.Enabled == nil || in.Revision == nil || json.Unmarshal(in.Rate, &rate) != nil {
		return errors.New("incomplete video_read group policy")
	}
	out := GroupVideoReadPolicy{Enabled: *in.Enabled, RateMultiplier: rate, Revision: *in.Revision}
	if !out.valid() {
		return errors.New("invalid video_read multiplier or revision")
	}
	*p = out
	return nil
}

func (s *SettingService) readGroupVideoRead(ctx context.Context, id int64) (GroupVideoReadPolicy, *string, error) {
	if s == nil || s.settingRepo == nil {
		return GroupVideoReadPolicy{}, nil, errors.New("video_read settings unavailable")
	}
	dbCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	key := GroupVideoReadSettingKey(id)
	values, err := s.settingRepo.GetMultiple(dbCtx, []string{key})
	if err != nil {
		return GroupVideoReadPolicy{}, nil, err
	}
	raw, found := values[key]
	if !found {
		return GroupVideoReadPolicy{Enabled: true}, nil, nil
	}
	var p GroupVideoReadPolicy
	if err := json.Unmarshal([]byte(raw), &p); err != nil || p.Revision == 0 {
		return GroupVideoReadPolicy{}, nil, errors.New("invalid stored video_read group policy")
	}
	return p, &raw, nil
}

func (s *SettingService) GetGroupVideoRead(ctx context.Context, id int64) (GroupVideoReadPolicy, error) {
	p, _, err := s.readGroupVideoRead(ctx, id)
	return p, err
}

type groupVideoReadWriter interface {
	CompareAndSwapGroupVideoRead(ctx context.Context, id int64, previous *string, next string) (bool, error)
}

func (s *SettingService) UpdateGroupVideoRead(ctx context.Context, id int64, p GroupVideoReadPolicy) (GroupVideoReadPolicy, error) {
	if !p.valid() || p.Revision == 1<<53-1 || id <= 0 {
		return GroupVideoReadPolicy{}, infraerrors.BadRequest("INVALID_GROUP_VIDEO_READ", "视频识别设置无效")
	}
	current, previous, err := s.readGroupVideoRead(ctx, id)
	if err != nil {
		return GroupVideoReadPolicy{}, err
	}
	conflict := infraerrors.Conflict("GROUP_VIDEO_READ_CONFLICT", "分组或视频识别设置已变更，请重新打开后再保存")
	if current.Revision != p.Revision {
		return GroupVideoReadPolicy{}, conflict
	}
	writer, ok := s.settingRepo.(groupVideoReadWriter)
	if !ok {
		return GroupVideoReadPolicy{}, errors.New("video_read group writer unavailable")
	}
	p.Revision++
	data, err := json.Marshal(p)
	if err != nil {
		return GroupVideoReadPolicy{}, err
	}
	updated, err := writer.CompareAndSwapGroupVideoRead(ctx, id, previous, string(data))
	if err != nil {
		return GroupVideoReadPolicy{}, err
	}
	if !updated {
		return GroupVideoReadPolicy{}, conflict
	}
	return p, nil
}

type videoReadGroupSnapshot struct {
	id     int64
	policy GroupVideoReadPolicy
}
type videoReadGroupPolicyKey struct{}
type videoReadGroupRateKey struct{}

func videoReadGroupID(k *APIKey) int64 {
	if k != nil {
		if k.GroupID != nil && *k.GroupID > 0 {
			return *k.GroupID
		}
		if k.Group != nil {
			return k.Group.ID
		}
	}
	return 0
}

func WithVideoReadGroupPolicy(ctx context.Context, k *APIKey, p GroupVideoReadPolicy) context.Context {
	return context.WithValue(ctx, videoReadGroupPolicyKey{}, videoReadGroupSnapshot{videoReadGroupID(k), p})
}

func (s *OpenAIGatewayService) VideoReadGroupPolicy(ctx context.Context, k *APIKey) (GroupVideoReadPolicy, error) {
	id := videoReadGroupID(k)
	if id <= 0 || s == nil || s.settingService == nil {
		return GroupVideoReadPolicy{Enabled: true}, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if snap, ok := ctx.Value(videoReadGroupPolicyKey{}).(videoReadGroupSnapshot); ok && snap.id == id {
		return snap.policy, nil
	}
	return s.settingService.GetGroupVideoRead(ctx, id)
}

// Only a verified analysis request can carry a rate into reservation and
// settlement. Merely checking permissions (e.g. for upload) does not set it.
func WithVideoReadGroupRate(ctx context.Context, rate *float64) context.Context {
	if rate == nil {
		return ctx
	}
	return context.WithValue(ctx, videoReadGroupRateKey{}, *rate)
}

func VideoReadGroupRate(ctx context.Context) *float64 {
	if ctx != nil {
		if rate, ok := ctx.Value(videoReadGroupRateKey{}).(float64); ok {
			return &rate
		}
	}
	return nil
}
