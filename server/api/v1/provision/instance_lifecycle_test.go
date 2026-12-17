package provision

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"oneclickvirt/global"
	"oneclickvirt/model/auth"
	"oneclickvirt/model/provider"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestDirectInstanceLifecycleWithoutProvision(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	previous := global.APP_DB
	global.APP_DB = db
	t.Cleanup(func() { global.APP_DB = previous; _ = pool.Close() })
	if err := db.AutoMigrate(&provider.Provider{}); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`CREATE TABLE instances (id integer PRIMARY KEY, provider_id integer, name text, status text, is_frozen bool, expires_at datetime,
			max_traffic bigint, traffic_limited bool, traffic_limit_reason text, traffic_stopped bool,
			traffic_stopped_at datetime, desired_state text, updated_at datetime, deleted_at datetime)`,
		`INSERT INTO instances (id,provider_id,name,status,is_frozen,max_traffic,traffic_limited,traffic_stopped,desired_state) VALUES
			(42,15,'sample.domain','stopped',false,128,true,true,'running'),
			(43,15,'free.domain','running',false,128,false,false,'running'),
			(44,15,'frozen.domain','running',true,128,false,false,'running')`,
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	node := provider.Provider{ID: 15, Name: "node", Type: "docker", OwnerAdminID: 9}
	if err := db.Create(&node).Error; err != nil {
		t.Fatal(err)
	}

	r := gin.New()
	authContext := auth.AuthContext{UserID: 9, UserType: "normal_admin"}
	r.Use(func(c *gin.Context) { c.Set("auth_context", &authContext) })
	RegisterDirectLifecycleRoutes(r.Group("/api/v1/provisions/instances"))
	request := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/v1/provisions/instances"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer jwt")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}
	const q = "?providerId=15&domain=sample.domain"
	for _, tc := range []struct {
		method, path, body string
		status             int
		expected           string
	}{
		{http.MethodGet, "/42/traffic" + q, "", 200, `"limitMB":128`},
		{http.MethodPut, "/42/traffic" + q, `{"trafficLimitMB":100}`, 409, "METERING_DISABLED"},
		{http.MethodPut, "/42/traffic" + q, `{"trafficLimitMB":0}`, 200, `"limitMB":0`},
		{http.MethodGet, "/42/traffic" + q, "", 200, `"limitMB":0`},
		{http.MethodPost, "/42/power" + q, `{"action":"start"}`, 409, "TRAFFIC_LOCKED"},
		{http.MethodPost, "/42/power" + q, `{"action":"stop"}`, 200, "实例已保持停机"},
		{http.MethodPost, "/43/power?providerId=15&domain=free.domain", `{"action":"start"}`, 200, "实例已经运行"},
		{http.MethodPost, "/44/power?providerId=15&domain=frozen.domain", `{"action":"restart"}`, 409, "INSTANCE_NOT_READY"},
		{http.MethodPost, "/42/power" + q, `{"action":"rebuild"}`, 400, "INVALID_PROVISION"},
		{http.MethodPut, "/42/resources" + q, `{"name":"replacement","cpu":2}`, 400, "INVALID_PROVISION"},
		{http.MethodPut, "/42/resources?providerId=15&domain=SAMPLE.DOMAIN", `{"cpu":2}`, 404, "PROVISION_NOT_FOUND"},
		{http.MethodDelete, "/42?providerId=16&domain=sample.domain", "", 404, "PROVISION_NOT_FOUND"},
	} {
		rec := request(tc.method, tc.path, tc.body)
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.expected) {
			t.Fatalf("%s %s = %d: %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
	var guest provider.Instance
	if err := db.Take(&guest, 42).Error; err != nil || guest.TrafficStopped || guest.DesiredState != "stopped" || guest.TrafficLimited != true {
		t.Fatalf("explicit stop did not keep a traffic-stopped guest off: %+v, %v", guest, err)
	}
	authContext.UserID = 8
	if rec := request(http.MethodDelete, "/42"+q, ""); rec.Code != 404 {
		t.Fatalf("outside owner could delete instance: %d %s", rec.Code, rec.Body.String())
	}
	authContext.UserID = 9
	authContext.APITokenID, authContext.APITokenProviderID = 99, 15
	if rec := request(http.MethodGet, "/42/traffic"+q, ""); rec.Code != 404 {
		t.Fatalf("Provision token could use direct ID: %d %s", rec.Code, rec.Body.String())
	}
}
