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
	oldDB := global.APP_DB
	global.APP_DB = db
	t.Cleanup(func() { global.APP_DB = oldDB; _ = pool.Close() })
	if err := db.AutoMigrate(&provider.Instance{}, &monitoring.PmacctTrafficRecord{}); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		`CREATE TABLE providers (id INTEGER PRIMARY KEY, owner_admin_id INT, name TEXT, max_traffic INT, enable_traffic_control BOOLEAN, traffic_limited BOOLEAN, traffic_count_mode TEXT, traffic_multiplier REAL, traffic_reset_day INT, deleted_at DATETIME)`,
		`INSERT INTO providers (id,owner_admin_id,name,max_traffic,enable_traffic_control,traffic_limited,traffic_count_mode,traffic_multiplier,traffic_reset_day) VALUES (1,7,'own-node',1000,true,true,'both',1,5),(2,8,'other-node',2000,true,false,'both',1,1),(3,7,'off-node',3000,false,false,'both',1,1)`,
	} {
		if err := db.Exec(query).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, instance := range []provider.Instance{
		{ID: 1, ProviderID: 1, Name: "owned-vm", Password: "not-for-traffic", MaxTraffic: 128, TrafficLimited: true, TrafficLimitReason: "instance"},
		{ID: 2, ProviderID: 2, Name: "other-vm", Password: "not-for-traffic", MaxTraffic: 256},
		{ID: 3, ProviderID: 3, Name: "off-vm", Password: "not-for-traffic", MaxTraffic: 32},
	} {
		if err := db.Create(&instance).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&monitoring.PmacctTrafficRecord{InstanceID: 1, ProviderID: 1, Timestamp: time.Now().Add(-time.Minute), RxBytes: 2 << 20, TxBytes: 3 << 20}).Error; err != nil {
		t.Fatal(err)
	}
	req := func(user uint, role, method, path, body string) *httptest.ResponseRecorder {
		engine := gin.New()
		engine.Use(func(c *gin.Context) {
			c.Set("auth_context", &authmodel.AuthContext{UserID: user, UserType: role})
		})
		api := &AdminTrafficAPI{}
		engine.GET("/traffic/instances", api.ListInstanceTraffic)
		engine.PUT("/traffic/instances/:id", api.UpdateInstanceTrafficQuota)
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, r)
		return rec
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
