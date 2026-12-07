// skillshare.go 技能分享任务（skill_share）所需的上游调用。
//
// 官方客户端流程（对齐 L0NE-6/WorkBuddy-Daily 5.9.3 实测）：
//  1. POST {chatBase}/v2/operation-platform/market/skill/list 取一个市场技能
//  2. POST https://open.workbuddy.cn/api/v2/open-platform/asset-shares/c2c/channels
//     创建真实 asset-share 渠道（ways = link / wxacode / wxapath）
//  3. 上报桌面事件 skill_share_channel_action（panel 动作带 channel_id）
package upstream

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
)

// MarketSkill 市场技能条目（只取分享需要的最小字段）。
type MarketSkill struct {
	ID          string
	Name        string
	Description string
}

// SkillShareChannel 创建成功后的渠道信息。
type SkillShareChannel struct {
	ChannelID string
	ShareCode string
	Link      string
}

// MarketSkillList 拉市场技能列表（官方分享入口要求 asset_source=market 的真实技能）。
func (c *Client) MarketSkillList(a *auth.Auth) ([]MarketSkill, error) {
	body := map[string]any{"page": 1, "page_size": 20}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost,
		c.chatBase(a)+"/v2/operation-platform/market/skill/list", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+a.AccessTokenValue())
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", desktopUAFor(a))
	req.Header.Set("X-Domain", "copilot.tencent.com")
	req.Header.Set("X-Product", "SaaS")
	if a.UID != "" {
		req.Header.Set("X-User-Id", a.UID)
	}
	data, err := c.doJSON(req, a)
	if err != nil {
		return nil, err
	}
	var out struct {
		Skills []struct {
			SkillID       string `json:"skill_id"`
			ID            string `json:"id"`
			DisplayNameZH string `json:"display_name_zh"`
			Name          string `json:"name"`
			DisplayNameEN string `json:"display_name_en"`
			DescriptionZH string `json:"description_zh"`
			Description   string `json:"description"`
		} `json:"skills"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("skill list parse: %w", err)
	}
	list := make([]MarketSkill, 0, len(out.Skills))
	for _, s := range out.Skills {
		id := s.SkillID
		if id == "" {
			id = s.ID
		}
		if id == "" {
			continue
		}
		name := s.DisplayNameZH
		if name == "" {
			name = s.Name
		}
		if name == "" {
			name = s.DisplayNameEN
		}
		desc := s.DescriptionZH
		if desc == "" {
			desc = s.Description
		}
		list = append(list, MarketSkill{ID: id, Name: name, Description: desc})
	}
	return list, nil
}

// CreateSkillShareChannel 创建真实 asset-share 渠道（官方 5.9.3 同款请求体）。
// 返回 channel_id / share_code / 链接；缺任一关键字段都视为失败（上游可能改版）。
func (c *Client) CreateSkillShareChannel(a *auth.Auth, skillID, name, desc string) (SkillShareChannel, error) {
	if skillID == "" {
		return SkillShareChannel{}, fmt.Errorf("skill id 为空")
	}
	assetRef, _ := json.Marshal(map[string]string{"asset_id": skillID})
	body := map[string]any{
		"asset_kind":   "skill",
		"asset_source": "market",
		"asset_ref":    string(assetRef),
		"ways":         []string{"link", "wxacode", "wxapath"},
		"extra": map[string]any{
			"name":              name,
			"description":       desc,
			"shareKey":          skillID,
			"marketplaceSource": "builtin-market",
		},
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return SkillShareChannel{}, err
	}
	req, err := http.NewRequest(http.MethodPost,
		"https://open.workbuddy.cn/api/v2/open-platform/asset-shares/c2c/channels", bytes.NewReader(raw))
	if err != nil {
		return SkillShareChannel{}, err
	}
	req.Header.Set("Authorization", "Bearer "+a.AccessTokenValue())
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("User-Agent", desktopUAFor(a))
	req.Header.Set("X-Domain", "copilot.tencent.com")
	if a.UID != "" {
		req.Header.Set("X-User-Id", a.UID)
	}
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return SkillShareChannel{}, err
	}
	defer resp.Body.Close()
	payload, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return SkillShareChannel{}, fmt.Errorf("分享接口 HTTP %d: %s", resp.StatusCode, clipText(string(payload), 120))
	}
	var out struct {
		Code int `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			ShareCode string `json:"share_code"`
			ChannelID string `json:"channel_id"`
			Ways      []struct {
				ShareWay    string `json:"share_way"`
				ResourceRef string `json:"resource_ref"`
			} `json:"ways"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &out); err != nil {
		return SkillShareChannel{}, fmt.Errorf("分享接口非 JSON: %s", clipText(string(payload), 120))
	}
	if out.Code != 0 && out.Code != 200 {
		return SkillShareChannel{}, fmt.Errorf("分享接口 code=%d msg=%s", out.Code, clipText(out.Msg, 120))
	}
	ch := SkillShareChannel{ChannelID: out.Data.ChannelID, ShareCode: out.Data.ShareCode}
	for _, w := range out.Data.Ways {
		if w.ShareWay == "link" {
			ch.Link = w.ResourceRef
			break
		}
	}
	if ch.ChannelID == "" || ch.ShareCode == "" || ch.Link == "" {
		return SkillShareChannel{}, fmt.Errorf("分享接口缺 channel_id/share_code/link")
	}
	return ch, nil
}

func clipText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
