package provision

import (
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	adminAPI "oneclickvirt/api/v1/admin"
	userAPI "oneclickvirt/api/v1/user"
	"oneclickvirt/global"
	providerModel "oneclickvirt/model/provider"
	service "oneclickvirt/service/provision"
	trafficService "oneclickvirt/service/traffic"
	"oneclickvirt/utils"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

const consoleCookie = "oneclickvirt_provision_console"
const ticketLifetime = 2 * time.Minute

type consoleTicket struct {
	InstanceID uint `json:"instanceId"`
	ProviderID uint `json:"providerId"`
	jwt.RegisteredClaims
}

func consoleKey() []byte {
	root := utils.GetJWTKey()
	if root == "" {
		return nil
	}
	mac := hmac.New(sha256.New, []byte(root))
	_, _ = mac.Write([]byte("oneclickvirt/provision/console/v1"))
	return mac.Sum(nil)
}

func signConsoleTicket(key []byte, id, provider uint, expiry time.Time) (string, error) {
	if len(key) == 0 {
		return "", service.ErrUnavailable
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, consoleTicket{
		InstanceID: id, ProviderID: provider, RegisteredClaims: jwt.RegisteredClaims{
			Audience: jwt.ClaimStrings{"provision-console"}, ExpiresAt: jwt.NewNumericDate(expiry),
		},
	}).SignedString(key)
}

func parseConsoleTicket(raw string, key []byte, id uint, at time.Time) (consoleTicket, bool) {
	var claims consoleTicket
	if len(key) == 0 || len(raw) > 1024 {
		return claims, false
	}
	tok, err := jwt.ParseWithClaims(raw, &claims, func(*jwt.Token) (any, error) { return key, nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}), jwt.WithAudience("provision-console"),
		jwt.WithExpirationRequired(), jwt.WithTimeFunc(func() time.Time { return at }))
	return claims, err == nil && tok.Valid && id != 0 && claims.InstanceID == id && claims.ProviderID != 0
}

func MintConsole(c *gin.Context) {
	actor, ok := operator(c)
	if !ok {
		return
	}
	result, err := service.NewService().Get(c.Request.Context(), actor, c.Param("provisionId"))
	if err != nil {
		writeError(c, err)
		return
	}
	if result.Status != "succeeded" || result.Instance == nil {
		writeError(c, service.ErrInstanceNotReady)
		return
	}
	vm := result.Instance
	expiry := time.Now().Add(ticketLifetime).Truncate(time.Second)
	token, err := signConsoleTicket(consoleKey(), vm.ID, vm.ProviderID, expiry)
	if err != nil {
		writeError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	// Keep the bearer out of access logs, referrers and WebSocket request URLs.
	link := fmt.Sprintf("/#/provision-console/%d/%s", vm.ID, token)
	c.JSON(http.StatusOK, gin.H{"code": 200, "data": gin.H{"url": link, "expiresAt": expiry}})
}

func provisionConsolePath(id uint) string {
	return fmt.Sprintf("/api/v1/public/provision-console/%d", id)
}

func consoleID(c *gin.Context) uint {
	id, _ := strconv.ParseUint(c.Param("instanceId"), 10, 32)
	return uint(id)
}

func sameConsoleOrigin(c *gin.Context) bool {
	if site := c.GetHeader("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return false
	}
	origin := c.GetHeader("Origin")
	if origin == "" {
		return true
	}
	schemes, hosts := utils.RequestOriginCandidates(c.Request)
	return utils.OriginMatchesAnyHost(origin, schemes, hosts) ||
		utils.OriginMatchesFrontend(origin, global.GetAppConfig().System.FrontendURL)
}

func consoleHeaders(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
}

func ExchangeConsoleTicket(c *gin.Context) {
	consoleHeaders(c)
	if !sameConsoleOrigin(c) {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	var body struct {
		Ticket string `json:"ticket"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1200)
	if c.ShouldBindJSON(&body) != nil {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	now := time.Now()
	id := consoleID(c)
	claims, ok := parseConsoleTicket(body.Ticket, consoleKey(), id, now)
	if !ok {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	secure := c.Request.TLS != nil || strings.HasPrefix(utils.NormalizeOrigin(c.GetHeader("Origin")), "https://") ||
		strings.EqualFold(strings.TrimSpace(strings.Split(c.GetHeader("X-Forwarded-Proto"), ",")[0]), "https")
	http.SetCookie(c.Writer, &http.Cookie{Name: consoleCookie, Value: body.Ticket, Path: provisionConsolePath(id),
		Expires: claims.ExpiresAt.Time, MaxAge: max(1, int(claims.ExpiresAt.Sub(now).Seconds())), HttpOnly: true,
		Secure: secure, SameSite: http.SameSiteStrictMode})
	c.Status(http.StatusNoContent)
}

func consoleInstance(c *gin.Context) (uint, bool) {
	consoleHeaders(c)
	if !sameConsoleOrigin(c) {
		c.AbortWithStatus(http.StatusForbidden)
		return 0, false
	}
	raw, _ := c.Cookie(consoleCookie)
	id := consoleID(c)
	claims, ok := parseConsoleTicket(raw, consoleKey(), id, time.Now())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"code": 401, "msg": "控制台链接已失效，请从魔方财务重新打开。"})
		return 0, false
	}
	var vm providerModel.Instance
	if err := global.APP_DB.WithContext(c.Request.Context()).Select("id", "user_id", "is_frozen", "expires_at", "status").
		Where("id = ? AND provider_id = ?", id, claims.ProviderID).Take(&vm).Error; err != nil {
		c.AbortWithStatus(http.StatusNotFound)
		return 0, false
	}
	if vm.IsFrozen || vm.Status != "running" || (vm.ExpiresAt != nil && !vm.ExpiresAt.After(time.Now())) ||
		trafficService.NewThreeTierLimitService().EnsureUserInstanceOperationAllowed(vm.UserID, id, "console") != nil {
		c.JSON(http.StatusForbidden, gin.H{"code": 403, "msg": "实例未运行、已过期、被冻结或受流量限制。"})
		return 0, false
	}
	return id, true
}

func allowedTerminal(protocol string) bool {
	switch protocol {
	case "serial", "exec", "attach":
		return true
	}
	return false
}

func ConsoleInfo(c *gin.Context) {
	id, ok := consoleInstance(c)
	if !ok {
		return
	}
	info, err := adminAPI.BuildInstanceConsoleInfoForAdmin(id)
	if err != nil {
		c.AbortWithStatus(http.StatusBadGateway)
		return
	}
	out := make([]gin.H, 0)
	caps, _ := info["capabilities"].([]gin.H)
	for _, cap := range caps {
		protocol, _ := cap["protocol"].(string)
		terminal, _ := cap["terminal"].(bool)
		if protocol != "vnc" && !(terminal && allowedTerminal(protocol)) {
			continue
		}
		out = append(out, gin.H{"protocol": protocol, "available": cap["available"], "terminal": terminal,
			"reason": "节点未提供可用的控制台，请检查 OneClickVirt 管理后台。"})
	}
	c.JSON(http.StatusOK, gin.H{"code": 200, "data": gin.H{"capabilities": out, "reason": "该节点未提供可用的 VNC 或终端控制台。"}})
}

func ConsoleVNC(c *gin.Context) {
	id, ok := consoleInstance(c)
	if !ok {
		return
	}
	if c.Query("protocol") != "vnc" {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	adminAPI.ProxyInstanceConsoleForAdmin(c, id)
}

func ConsoleTerminal(c *gin.Context) {
	id, ok := consoleInstance(c)
	if !ok {
		return
	}
	protocol := c.Query("protocol")
	if !allowedTerminal(protocol) {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	target, err := adminAPI.ResolveInstanceConsoleTerminalForAdmin(id, protocol)
	if err != nil {
		c.AbortWithStatus(http.StatusBadGateway)
		return
	}
	userAPI.ProxyResolvedInstanceConsoleTerminalWebSocket(c, target)
}
