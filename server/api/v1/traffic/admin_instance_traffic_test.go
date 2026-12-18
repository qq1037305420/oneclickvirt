package traffic

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"oneclickvirt/global"
	authmodel "oneclickvirt/model/auth"
	"oneclickvirt/model/monitoring"
	"oneclickvirt/model/provider"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestAdminTrafficEditsOnlyAuthorizedInstance(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	testAdminInstanceTraffic(t, db)
}

func testAdminInstanceTraffic(t *testing.T, db *gorm.DB) {
	t.Helper()
	oldDB := global.APP_DB
	global.APP_DB = db
	t.Cleanup(func() { global.APP_DB = oldDB })
	if err := db.AutoMigrate(&provider.Provider{}); err != nil {
		t.Fatal(err)
	}
	// These index names are shared by both models. SQLite and PostgreSQL
	// require names to be unique across tables; the indexes aren't needed here.
	for _, name := range []string{"idx_frozen", "idx_status"} {
		if err := db.Migrator().DropIndex(&provider.Provider{}, name); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.AutoMigrate(&provider.Instance{}, &monitoring.PmacctTrafficRecord{}); err != nil {
		t.Fatal(err)
	}
	for _, node := range []provider.Provider{
		{ID: 1, UUID: "test-node-1", Type: "lxd", OwnerAdminID: 7, Name: "own-node", MaxTraffic: 1000, EnableTrafficControl: true, TrafficLimited: true},
		{ID: 2, UUID: "test-node-2", Type: "lxd", OwnerAdminID: 8, Name: "other-node", MaxTraffic: 2000, EnableTrafficControl: true},
		{ID: 3, UUID: "test-node-3", Type: "lxd", OwnerAdminID: 7, Name: "off-node", MaxTraffic: 3000},
	} {
		if err := db.Create(&node).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, instance := range []provider.Instance{
		{ID: 1, ProviderID: 1, UserID: 17, Name: "owned-vm", Password: "not-for-traffic", MaxTraffic: 128, TrafficLimited: true, TrafficLimitReason: "instance"},
		{ID: 2, ProviderID: 2, Name: "other-vm", Password: "not-for-traffic", MaxTraffic: 256},
		{ID: 3, ProviderID: 3, UserID: 17, Name: "off-vm", Password: "not-for-traffic", MaxTraffic: 32},
	} {
		if err := db.Create(&instance).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&provider.Instance{ID: 4, ProviderID: 1, Name: "owned-deleted"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&provider.Instance{}, 4).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&provider.Instance{ID: 5, ProviderID: 1, Name: "own-unfiltered"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&monitoring.PmacctTrafficRecord{InstanceID: 1, ProviderID: 1, Timestamp: time.Now().Add(-time.Minute), RxBytes: 2 << 20, TxBytes: 3 << 20}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&provider.Provider{}).Where("id = ?", 3).Update("traffic_quota_visible", false).Error; err != nil {
		t.Fatal(err)
	}
	if err := ensureUserCanViewInstanceTraffic(17, 1); err != nil {
		t.Fatalf("visible traffic denied: %v", err)
	}
	if err := ensureUserCanViewInstanceTraffic(17, 3); err == nil {
		t.Fatal("hidden traffic was allowed")
	}
	if err := ensureUserCanViewInstanceTraffic(18, 1); err == nil {
		t.Fatal("another user's traffic was allowed")
	}
	req := func(user uint, role, method, path, body string) *httptest.ResponseRecorder {
		engine := gin.New()
		engine.Use(func(c *gin.Context) {
			c.Set("auth_context", &authmodel.AuthContext{UserID: user, UserType: role})
			c.Set("user_id", user)
			c.Set("user_type", role)
		})
		api := &AdminTrafficAPI{}
		engine.GET("/traffic/instances", api.ListInstanceTraffic)
		engine.PUT("/traffic/instances/:id", api.UpdateInstanceTrafficQuota)
		engine.GET("/traffic/instances/:id/history", (&UserTrafficAPI{}).GetInstanceTrafficHistory)
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, r)
		return rec
	}
	for _, tc := range []struct {
		id     string
		status int
	}{
		{"1", http.StatusOK}, {"3", http.StatusForbidden}, {"2", http.StatusForbidden},
	} {
		history := req(17, "user", http.MethodGet, "/traffic/instances/"+tc.id+"/history", "")
		if history.Code != tc.status {
			t.Fatalf("history %s = %d, want %d: %s", tc.id, history.Code, tc.status, history.Body)
		}
	}
	list := req(7, "normal_admin", http.MethodGet, "/traffic/instances?name=owned&pageSize=1", "")
	if list.Code != 200 || strings.Contains(list.Body.String(), "not-for-traffic") || strings.Contains(list.Body.String(), "other-vm") {
		t.Fatalf("unexpected list: %d %s", list.Code, list.Body)
	}
	var result struct {
		Data struct {
			List  []adminInstanceTrafficRow
			Total int
		}
	}
	if err := json.Unmarshal(list.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Data.Total != 1 || len(result.Data.List) != 1 {
		t.Fatalf("unexpected list: %+v", result)
	}
	row := result.Data.List[0]
	unfiltered := req(7, "normal_admin", http.MethodGet, "/traffic/instances?page=2&pageSize=2", "")
	if err := json.Unmarshal(unfiltered.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if unfiltered.Code != 200 || result.Data.Total != 3 || len(result.Data.List) != 1 || result.Data.List[0].ID != 1 {
		t.Fatalf("unexpected page 2: %d %s", unfiltered.Code, unfiltered.Body)
	}
	if row.ID != 1 || row.UsedMB == nil || *row.UsedMB != 5 || row.ResetsAt == nil || !row.NodeLimited || row.LimitMB != 128 {
		t.Fatalf("wrong instance traffic: %+v", row)
	}
	for _, tc := range []struct {
		id, body string
		code     int
	}{
		{"2", `{"limitMB":55}`, 404},
		{"3", `{"limitMB":55}`, 400},
		{"3", `{"limitMB":0}`, 200},
		{"1", `{}`, 400},
		{"1", `{"limitMB":-1}`, 400},
		{"1", `{"limitMB":1099511627777}`, 400},
		{"1", `{"limitMB":512,"name":"not-an-edit"}`, 200},
		{"1", `{"limitMB":512}`, 200},
	} {
		r := req(7, "normal_admin", http.MethodPut, "/traffic/instances/"+tc.id, tc.body)
		if r.Code != tc.code {
			t.Fatalf("edit %s %s = %d, want %d: %s", tc.id, tc.body, r.Code, tc.code, r.Body)
		}
	}
	var instance provider.Instance
	if err := db.First(&instance, 1).Error; err != nil || instance.MaxTraffic != 512 || instance.Name != "owned-vm" || !instance.TrafficLimited {
		t.Fatalf("unexpected updated instance: quota=%d name=%s limited=%v error=%v", instance.MaxTraffic, instance.Name, instance.TrafficLimited, err)
	}
	var nodeQuota int64
	if err := db.Table("providers").Select("max_traffic").Where("id=1").Scan(&nodeQuota).Error; err != nil || nodeQuota != 1000 {
		t.Fatalf("node quota was modified: %d %v", nodeQuota, err)
	}
}
