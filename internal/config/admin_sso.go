package config

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
)

type AdminSSO struct {
	Issuer string
	Secret string
	Grants map[string]string
}

var adminSubject = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

func (c Config) adminSSO(get func(string) string) (AdminSSO, error) {
	s := AdminSSO{Issuer: get("ADMIN_SSO_ISSUER"), Secret: get("ADMIN_SSO_SECRET"), Grants: map[string]string{}}
	grants := get("ADMIN_SSO_GRANTS")
	if s.Issuer == "" && s.Secret == "" && grants == "" {
		return s, nil
	}
	for _, origin := range []string{s.Issuer, c.NotifyBaseURL} {
		u, err := url.Parse(origin)
		if err != nil || u.Hostname() == "" || u.User != nil || u.Scheme+"://"+u.Host != origin ||
			(u.Scheme != "https" && !(c.Environment != "production" && u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost"))) {
			return AdminSSO{}, errors.New("管理台与总部必须使用受信任的 HTTPS 源地址")
		}
	}
	if s.Issuer == c.NotifyBaseURL || len(s.Secret) < 32 || s.Secret == c.AdminToken || s.Secret == c.ConfirmationToken || s.Secret == c.MasterKey {
		return AdminSSO{}, errors.New("单点登录需要独立的总部地址与至少 32 字节的专用密钥")
	}
	if grants != "" {
		for _, pair := range strings.Split(grants, ",") {
			subject, role, ok := strings.Cut(strings.TrimSpace(pair), ":")
			if !ok || !adminSubject.MatchString(subject) || s.Grants[subject] != "" ||
				(role != "super_admin" && role != "finance" && role != "operations" && role != "viewer") {
				return AdminSSO{}, errors.New("ADMIN_SSO_GRANTS 需要不重复的总部账号 UUID 与有效支付角色")
			}
			s.Grants[subject] = role
		}
	}
	return s, nil
}
