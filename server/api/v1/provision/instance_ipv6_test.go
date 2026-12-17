package provision

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"oneclickvirt/global"
	adminModel "oneclickvirt/model/admin"
	"oneclickvirt/model/auth"
	"oneclickvirt/model/provider"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestDirectIPv6HTTPAllowsConfiguredQuotaButKeepsEgressPolicy(t *testing.T) {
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

	if err := db.AutoMigrate(&provider.Provider{}, &provider.ProviderIPv6Pool{}, &adminModel.Task{}, &adminModel.SystemConfig{}); err != nil {
		t.Fatal(err)
	}
	node := provider.Provider{ID: 15, Name: "node", Type: "incus", OwnerAdminID: 9, EnableTrafficControl: true}
	if err := db.Create(&node).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&provider.Provider{ID: 16, Name: "ipv4-node", Type: "lxd", OwnerAdminID: 9}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&provider.ProviderIPv6Pool{ProviderID: node.ID, Address: "2a01:4f8:12::100", Source: "manual"}).Error; err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		"CREATE TABLE instances (id integer, provider_id integer, name text, network_type text, instance_type text, status text, public_ipv6 text, ipv6_address text, max_traffic integer, egress_profile_id text, deleted_at datetime)",
		"INSERT INTO instances VALUES (41,15,'already-routed','nat_ipv4','container','running','2a01:4f8:12::41','2a01:4f8:12::41',0,'',NULL)",
		"INSERT INTO instances VALUES (42,15,'ipv4-only','nat_ipv4','container','running','','',102400,'',NULL)",
		"INSERT INTO instances VALUES (43,15,'nat-frontend','nat_ipv4_ipv6','container','running','2a01:4f8:12::43','fd00::43',0,'',NULL)",
		"INSERT INTO instances VALUES (44,16,'no-ipv6-node','nat_ipv4','container','running','','',0,'',NULL)",
		"INSERT INTO instances VALUES (45,16,'dual-without-native-pool','nat_ipv4_ipv6','container','running','2a01:4f8:12::45','fd00::45',0,'',NULL)",
	} {
		if err := db.Exec(query).Error; err != nil {
			t.Fatal(err)
		}
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	actor := auth.AuthContext{UserID: 9, UserType: "normal_admin"}
	router.Use(func(c *gin.Context) { c.Set("auth_context", &actor) })
	RegisterDirectIPv6Routes(router.Group("/api/v1/provisions/instances"))
	request := func(method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/v1/provisions/instances/"+path, nil)
		req.Header.Set("Authorization", "Bearer jwt")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	got := request(http.MethodGet, "41/ipv6?providerId=15&domain=already-routed")
	if got.Code != 200 || !strings.Contains(got.Body.String(), `"address":"2a01:4f8:12::41"`) || got.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("allocated IPv6: %d %s", got.Code, got.Body.String())
	}
	const legacy = "43/ipv6?providerId=15&domain=nat-frontend"
	if got := request(http.MethodGet, "44/ipv6?providerId=16&domain=no-ipv6-node"); got.Code != 200 ||
		!strings.Contains(got.Body.String(), `"showPanel":false`) || !strings.Contains(got.Body.String(), `"canApply":false`) {
		t.Fatalf("IPv4-only node showed IPv6: %d %s", got.Code, got.Body.String())
	}
	if got := request(http.MethodGet, "45/ipv6?providerId=16&domain=dual-without-native-pool"); got.Code != 200 ||
		!strings.Contains(got.Body.String(), `"showPanel":true`) || !strings.Contains(got.Body.String(), `"canApply":false`) {
		t.Fatalf("legacy IPv6 remained hidden instead of asking for native pool: %d %s", got.Code, got.Body.String())
	}
	got = request(http.MethodGet, legacy)
	if got.Code != 200 || !strings.Contains(got.Body.String(), `"address":""`) || strings.Contains(got.Body.String(), "2a01:4f8:12::43") ||
		!strings.Contains(got.Body.String(), `"showPanel":true`) || !strings.Contains(got.Body.String(), `"canApply":true`) {
		t.Fatalf("NAT front end was mistaken for guest IPv6: %d %s", got.Code, got.Body.String())
	}
	if got := request(http.MethodPost, legacy); got.Code != 202 || !strings.Contains(got.Body.String(), `"status":"queued"`) {
		t.Fatalf("legacy dual-stack cannot request independent IPv6: %d %s", got.Code, got.Body.String())
	}
	if err := db.Exec("UPDATE provider_ipv6_pools SET is_allocated = true, instance_id = 43, independent_state = 'reserved' WHERE provider_id = 15").Error; err != nil {
		t.Fatal(err)
	}
	if got := request(http.MethodGet, legacy); got.Code != 200 || !strings.Contains(got.Body.String(), `"address":""`) {
		t.Fatalf("unconfirmed independent address published: %d %s", got.Code, got.Body.String())
	}
	if err := db.Exec("UPDATE provider_ipv6_pools SET independent_state = 'ready' WHERE provider_id = 15").Error; err != nil {
		t.Fatal(err)
	}
	if got := request(http.MethodGet, legacy); got.Code != 200 || !strings.Contains(got.Body.String(), `"address":"2a01:4f8:12::100"`) ||
		strings.Contains(got.Body.String(), "2a01:4f8:12::43") {
		t.Fatalf("missing verified add-on address: %d %s", got.Code, got.Body.String())
	}
	const target = "42/ipv6?providerId=15&domain=ipv4-only"
	if got := request(http.MethodGet, target); got.Code != 200 || !strings.Contains(got.Body.String(), `"showPanel":true`) ||
		!strings.Contains(got.Body.String(), `"canApply":false`) {
		t.Fatalf("exhausted pool did not preserve the panel: %d %s", got.Code, got.Body.String())
	}
	if err := db.Create(&provider.ProviderIPv6Pool{ProviderID: node.ID, Address: "2a01:4f8:12::101", Source: "manual"}).Error; err != nil {
		t.Fatal(err)
	}
	if got := request(http.MethodGet, target); got.Code != 200 || !strings.Contains(got.Body.String(), `"canApply":true`) {
		t.Fatalf("quota prevented applying: %d %s", got.Code, got.Body.String())
	}
	if err := db.Exec("UPDATE instances SET egress_profile_id = 'restricted' WHERE id = 42").Error; err != nil {
		t.Fatal(err)
	}
	if got := request(http.MethodPost, target); got.Code != 409 || !strings.Contains(got.Body.String(), "出站策略") {
		t.Fatalf("egress guard: %d %s", got.Code, got.Body.String())
	}
	if err := db.Exec("UPDATE instances SET egress_profile_id = '' WHERE id = 42").Error; err != nil {
		t.Fatal(err)
	}
	if got := request(http.MethodPost, target); got.Code != 202 || !strings.Contains(got.Body.String(), `"status":"queued"`) {
		t.Fatalf("quota prevented queuing: %d %s", got.Code, got.Body.String())
	}
	if got := request(http.MethodGet, "42/ipv6?providerId=15&domain=wrong"); got.Code != 404 {
		t.Fatalf("wrong domain accepted: %d %s", got.Code, got.Body.String())
	}
	actor.APITokenID, actor.APITokenProviderID = 71, 15
	if got := request(http.MethodGet, "41/ipv6?providerId=15&domain=already-routed"); got.Code != 404 {
		t.Fatalf("scoped token could read direct instance: %d %s", got.Code, got.Body.String())
	}
}
