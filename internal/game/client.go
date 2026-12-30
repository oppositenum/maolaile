package game

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	defaultLoginURL  = "https://login.11h5.com/account/api.php"
	defaultServerURL = "https://s147.11h5.com/"
	playURL          = "https://play.h5avu.com/game/?gameid=147&token="
)

// Client talks to the game login and zone servers.
type Client struct {
	HTTP      *http.Client
	LoginURL  string
	ServerURL string
}

func NewClient() *Client {
	return &Client{
		HTTP:      &http.Client{Timeout: 20 * time.Second},
		LoginURL:  defaultLoginURL,
		ServerURL: defaultServerURL,
	}
}

// LoginResult is a successful password login.
type LoginResult struct {
	UID   string
	Token string
}

// Zone is the session returned by zone enter.
type Zone struct {
	UID       string
	State     map[string]any
	ZoneToken string
	Nickname  string
	FamilyID  string
	ServerURL string
}

func (c *Client) Login(ctx context.Context, account, password string) (LoginResult, error) {
	query := url.Values{}
	query.Set("c", "login")
	query.Set("d", "auth")
	query.Set("uid", account)
	query.Set("password", password)
	query.Set("ver", strconv.FormatInt(time.Now().UnixMilli(), 10))
	body, err := c.getJSON(ctx, c.LoginURL+"?"+query.Encode())
	if err != nil {
		return LoginResult{}, err
	}
	if number(body["error"]) != 0 {
		return LoginResult{}, fmt.Errorf("账号或密码错误")
	}
	token, _ := body["token"].(string)
	uid := formatID(body["uid"])
	if token == "" || uid == "" {
		return LoginResult{}, fmt.Errorf("账号或密码错误")
	}
	return LoginResult{UID: uid, Token: token}, nil
}

func (c *Client) Enter(ctx context.Context, token string) (Zone, error) {
	query := url.Values{}
	query.Set("cmd", "enter")
	query.Set("token", token)
	query.Set("yyb", "0")
	query.Set("inviteId", "null")
	query.Set("share_from", "null")
	query.Set("cp_shareId", "null")
	query.Set("now", strconv.FormatInt(time.Now().UnixMilli(), 10))
	body, err := c.getJSON(ctx, c.ServerURL+"/zone?"+query.Encode())
	if err != nil {
		return Zone{}, err
	}
	zoneToken, _ := body["zoneToken"].(string)
	if zoneToken == "" {
		return Zone{}, fmt.Errorf("进区失败")
	}
	nickname, _ := body["nickname"].(string)
	if decoded, err := url.QueryUnescape(nickname); err == nil {
		nickname = decoded
	}
	for _, key := range []string{"token", "zoneToken", "password"} {
		delete(body, key)
	}
	return Zone{UID: formatID(body["uid"]), State: body,
		ZoneToken: zoneToken,
		Nickname:  nickname,
		FamilyID:  formatID(body["familyId"]),
		ServerURL: c.ServerURL,
	}, nil
}

// PlayURL is the browser address used by the old /login redirect.
func PlayURL(token string) string {
	return playURL + url.QueryEscape(token)
}

// Alive reads the current zone session. A missing session returns error 10004.
func (c *Client) Alive(ctx context.Context, baseURL, zoneToken string) (map[string]any, error) {
	if baseURL == "" {
		baseURL = c.ServerURL
	}
	query := url.Values{}
	query.Set("cmd", "alive")
	query.Set("token", zoneToken)
	query.Set("now", strconv.FormatInt(time.Now().UnixMilli(), 10))
	return c.getJSON(ctx, strings.TrimRight(baseURL, "/")+"/game?"+query.Encode())
}

// Call runs one game command with the account zone token.
func (c *Client) Call(ctx context.Context, baseURL, zoneToken, cmd string, extra url.Values) (map[string]any, error) {
	if baseURL == "" {
		baseURL = c.ServerURL
	}
	query := url.Values{}
	query.Set("cmd", cmd)
	query.Set("token", zoneToken)
	query.Set("now", strconv.FormatInt(time.Now().UnixMilli(), 10))
	for key, values := range extra {
		for _, value := range values {
			query.Set(key, value)
		}
	}
	return c.getJSON(ctx, strings.TrimRight(baseURL, "/")+"/game?"+query.Encode())
}

var ErrZoneExpired = errors.New("区服会话已失效")

func (c *Client) getJSON(ctx context.Context, rawURL string) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("游戏服地址无效")
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("游戏服请求失败，请检查网络")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("游戏服 HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, fmt.Errorf("读取游戏服响应失败: %w", err)
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, fmt.Errorf("游戏服响应不是 JSON")
	}
	if body == nil {
		return nil, fmt.Errorf("游戏服响应为空")
	}
	if number(body["error"]) == 10004 {
		return nil, ErrZoneExpired
	}
	if number(body["error"]) == 0 && req.URL.Query().Get("cmd") != "" {
		delete(body, "error")
	}
	return body, nil
}

func number(value any) float64 {
	switch n := value.(type) {
	case float64:
		return n
	case json.Number:
		f, _ := n.Float64()
		return f
	default:
		return -1
	}
}

func formatID(value any) string {
	switch n := value.(type) {
	case float64:
		return strconv.FormatInt(int64(n), 10)
	case string:
		return n
	case json.Number:
		return n.String()
	default:
		return ""
	}
}
