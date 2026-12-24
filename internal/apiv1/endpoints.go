package apiv1

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"

	"llmstack/internal/app"
)

// gatewayEndpoints 返回所有可用的网关 Base URL（当前访问域名 + 本机全部 IP）。
func gatewayEndpoints(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"data": buildGatewayURLs(a, c)})
	}
}

func buildGatewayURLs(a *app.App, c *gin.Context) []string {
	scheme := "http"
	if c.Request.TLS != nil || strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}

	host, port, err := net.SplitHostPort(c.Request.Host)
	if err != nil {
		host = c.Request.Host
		if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
			host = strings.Trim(host, "[]")
		}
		// 请求头没有端口时，回退监听地址中的端口
		if _, p, e := net.SplitHostPort(a.Cfg.HTTPAddr); e == nil {
			port = p
		}
	}

	prefix := strings.TrimRight(a.Cfg.GatewayPrefix, "/")
	path := prefix + "/v1"
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}

	if public := publicURLSetting(a); public != "" {
		return []string{public + path}
	}

	seen := map[string]bool{}
	hosts := make([]string, 0, 8)
	addHost := func(h string) {
		h = strings.TrimSpace(strings.Trim(h, "[]"))
		if h == "" || seen[h] {
			return
		}
		seen[h] = true
		hosts = append(hosts, h)
	}

	// 当前访问使用的非回环地址（局域网 IP / 域名）优先保留；localhost/127.0.0.1 不作为首选。
	if host != "" && !isLoopbackHost(host) {
		addHost(host)
	}

	// 本机非回环 IPv4 地址（优先局域网 IP，忽略 docker/veth 等虚拟网卡）
	if ifaces, err := net.Interfaces(); err == nil {
		ips := make([]string, 0, 4)
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			name := strings.ToLower(iface.Name)
			if strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "br-") ||
				strings.HasPrefix(name, "veth") || strings.HasPrefix(name, "virbr") ||
				strings.HasPrefix(name, "podman") || strings.HasPrefix(name, "cni") {
				continue
			}
			addrs, err := iface.Addrs()
			if err != nil {
				continue
			}
			for _, addr := range addrs {
				ipnet, ok := addr.(*net.IPNet)
				if !ok {
					continue
				}
				ip := ipnet.IP.To4()
				if ip == nil || ip.IsUnspecified() || ip.IsLoopback() || !ip.IsPrivate() {
					continue
				}
				ips = append(ips, ip.String())
			}
		}
		sort.Strings(ips)
		for _, ip := range ips {
			addHost(ip)
		}
	}

	// 回环地址仅作为最后兜底，避免默认展示 127.0.0.1。
	addHost("127.0.0.1")

	out := make([]string, 0, len(hosts))
	for _, h := range hosts {
		hp := h
		if port != "" {
			hp = net.JoinHostPort(h, port)
		}
		out = append(out, scheme+"://"+hp+path)
	}
	return out
}

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(strings.Trim(host, "[]")))
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// normalizePublicURL 校验并归一化公开访问地址（仅允许 http(s) origin）。
func normalizePublicURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	raw = strings.TrimRight(raw, "/")
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", errors.New("public_url must be an http(s) origin such as https://gateway.example.com")
	}
	return u.Scheme + "://" + u.Host, nil
}

func publicURLSetting(a *app.App) string {
	v, err := a.GetSetting("public_url")
	if err != nil {
		return ""
	}
	norm, err := normalizePublicURL(v)
	if err != nil {
		return ""
	}
	return norm
}
