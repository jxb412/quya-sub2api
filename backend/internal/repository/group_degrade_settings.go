package repository

import (
	"context"

	"github.com/Wei-Shaw/sub2api/ent/setting"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// History and unrelated settings (including secrets) are not needed by the timer.
func (r *settingRepository) ListGroupDegradeSettings(ctx context.Context) (map[string]string, error) {
	rows, err := r.client.Setting.Query().Where(setting.KeyHasPrefix(service.GroupDegradePrefix)).Select(setting.FieldKey, setting.FieldValue).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, row := range rows {
		out[row.Key] = row.Value
	}
	return out, nil
}
