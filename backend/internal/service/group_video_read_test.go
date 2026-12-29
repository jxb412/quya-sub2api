package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGroupVideoReadPolicyValidation(t *testing.T) {
	for _, input := range []string{
		`{"enabled":true,"revision":0}`,
		`{"enabled":null,"rate_multiplier":1,"revision":0}`,
		`{"enabled":true,"rate_multiplier":null}`,
		`{"enabled":true,"rate_multiplier":0.00001,"revision":1}`,
		`{"enabled":true,"rate_multiplier":-1,"revision":1}`,
		`{"enabled":true,"rate_multiplier":10001,"revision":1}`,
		`{"enabled":true,"rate_multiplier":"0","revision":1}`,
		`{"enabled":true,"rate_multiplier":null,"revision":1,"group_id":5}`,
	} {
		require.Error(t, json.Unmarshal([]byte(input), &GroupVideoReadPolicy{}), input)
	}
	var p GroupVideoReadPolicy
	require.NoError(t, json.Unmarshal([]byte(`{"enabled":true,"rate_multiplier":1.2345,"revision":0}`), &p))
	require.Equal(t, 1.2345, *p.RateMultiplier)
}
