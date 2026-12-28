package admin

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGroupDegradeRecoveryAccessAndInput(t *testing.T) {
	h := NewGroupHandler(nil, nil, nil)
	for _, tc := range []struct {
		handler      gin.HandlerFunc
		method, body string
		restricted   bool
		want         int
	}{
		{h.GetDegradeRecovery, "GET", "", true, 403},
		{h.UpdateDegradeRecovery, "PUT", `{"checks":["quick"],"revision":0}`, true, 403},
		{h.RunDegradeRecovery, "POST", `{"account_ids":[7],"revision":1}`, true, 403},
		{h.UpdateDegradeRecovery, "PUT", `{"checks":["quick"]}`, false, 400},
		{h.UpdateDegradeRecovery, "PUT", `{"checks":["quick"],"revision":0,"auto_pause":true}`, false, 400},
		{h.RunDegradeRecovery, "POST", `{"revision":1,"account_ids":[7],"checks":["quick"]}`, false, 400},
		{h.RunDegradeRecovery, "POST", `{"revision":1,"account_ids":[7]}{}`, false, 400},
		{h.RunDegradeRecovery, "POST", `{"revision":0,"account_ids":[7]}`, false, 400},
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Params = gin.Params{{Key: "id", Value: "8"}}
		c.Request = httptest.NewRequest(tc.method, "/", strings.NewReader(tc.body))
		if tc.restricted {
			c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{}))
		}
		tc.handler(c)
		require.Equal(t, tc.want, w.Code, tc.body)
	}
}
