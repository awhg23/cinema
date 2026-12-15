package web

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	usernameRE = regexp.MustCompile(`^[\p{L}\p{N}_-]{2,24}$`)
	dateRE     = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

// tmdbImageHost is the only remote host we allow for the CORS fallback; keeping
// it fixed prevents the poster field from being used as a tracking pixel or an
// arbitrary URL injection.
const tmdbImageHost = "image.tmdb.org"

func validateUsername(raw string) (string, error) {
	u := strings.TrimSpace(raw)
	if !usernameRE.MatchString(u) {
		return "", errors.New("用户名需为 2–24 个字符，可用中英文、数字、下划线和短横线")
	}
	return u, nil
}

func validateDisplayName(raw, fallback string) (string, error) {
	d := strings.TrimSpace(raw)
	if d == "" {
		d = fallback
	}
	if n := utf8.RuneCountInString(d); n < 1 || n > 24 {
		return "", errors.New("昵称需为 1–24 个字符")
	}
	if strings.ContainsAny(d, "\r\n\t\x00") {
		return "", errors.New("昵称包含不允许的字符")
	}
	return d, nil
}

func validatePassword(pw string) error {
	if len(pw) < 8 {
		return errors.New("密码至少 8 位")
	}
	if len(pw) > 128 {
		return errors.New("密码最多 128 位")
	}
	return nil
}

func validateInviteCode(raw string) (string, error) {
	code := strings.ToUpper(strings.TrimSpace(raw))
	clean := strings.NewReplacer("-", "", " ", "", "_", "").Replace(code)
	if clean == "" {
		return "", nil // optional
	}
	if len(clean) != 8 {
		return "", errors.New("邀请码为 8 位字符，例如 K7F2-QW9M")
	}
	for _, r := range clean {
		if !strings.ContainsRune(inviteAlphabet, r) {
			return "", errors.New("邀请码包含无效字符，请检查后重试")
		}
	}
	return clean, nil
}

// inviteAlphabet mirrors auth.NewInviteCode's alphabet for validation.
const inviteAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

func validateTitle(raw string) (string, error) {
	t := strings.TrimSpace(raw)
	if t == "" {
		return "", errors.New("请填写片名")
	}
	if utf8.RuneCountInString(t) > 200 {
		return "", errors.New("片名过长（最多 200 字）")
	}
	if strings.ContainsAny(t, "\r\n\t\x00") {
		return "", errors.New("片名包含不允许的字符")
	}
	return t, nil
}

func validateYear(raw string) (*int, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return nil, nil
	}
	var y int
	if _, err := fmt.Sscanf(v, "%d", &y); err != nil || fmt.Sprintf("%d", y) != v {
		return nil, errors.New("年份需为四位数字")
	}
	if y < 1870 || y > 2100 {
		return nil, errors.New("年份需在 1870–2100 之间")
	}
	return &y, nil
}

func validateDirector(raw string) (string, error) {
	d := strings.TrimSpace(raw)
	if utf8.RuneCountInString(d) > 100 {
		return "", errors.New("导演姓名过长（最多 100 字）")
	}
	if strings.ContainsAny(d, "\r\n\t\x00") {
		return "", errors.New("导演姓名包含不允许的字符")
	}
	return d, nil
}

func validateWatchedOn(raw string, now time.Time, loc *time.Location) (string, error) {
	d := strings.TrimSpace(raw)
	if d == "" {
		return "", errors.New("请选择观看日期")
	}
	if !dateRE.MatchString(d) {
		return "", errors.New("观看日期格式不正确")
	}
	t, err := time.ParseInLocation("2006-01-02", d, loc)
	if err != nil {
		return "", errors.New("观看日期不合法")
	}
	if t.Year() < 1900 {
		return "", errors.New("观看日期太早")
	}
	if t.After(now.In(loc).AddDate(0, 0, 1)) {
		return "", errors.New("观看日期不能晚于今天")
	}
	return d, nil
}

func validateCommentBody(raw string) (string, error) {
	body := strings.TrimSpace(raw)
	if body == "" {
		return "", errors.New("短评不能为空")
	}
	if utf8.RuneCountInString(body) > 500 {
		return "", errors.New("短评最多 500 字")
	}
	return body, nil
}

// validateTMDBImageURL checks the remote poster fallback.
func validateTMDBImageURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if len(raw) > 500 {
		return "", errors.New("海报地址过长")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", errors.New("海报地址无效")
	}
	if u.Scheme != "https" || !strings.EqualFold(u.Host, tmdbImageHost) {
		return "", errors.New("海报地址仅支持 TMDB 图片域名")
	}
	if !strings.HasPrefix(u.Path, "/t/p/") {
		return "", errors.New("海报地址路径无效")
	}
	lower := strings.ToLower(u.Path)
	if !strings.HasSuffix(lower, ".jpg") && !strings.HasSuffix(lower, ".jpeg") &&
		!strings.HasSuffix(lower, ".png") && !strings.HasSuffix(lower, ".webp") {
		return "", errors.New("海报地址需指向图片文件")
	}
	return u.String(), nil
}
