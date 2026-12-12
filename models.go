package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// 菜单「模型 ▸ 供应商 ▸ 具体模型」里每个供应商（profile）可选的模型：
//   - profile 配了 models 就用它；
//   - 没配就问供应商的 /models 接口（OpenAI 兼容的标准接口），结果只缓存在内存里；
//   - 都没有就只有当前的 model。当前的 model 总在列表里。

var (
	modelCacheMu sync.Mutex
	modelCache   = map[string][]string{} // profile 名 → /models 查到的模型
	modelAsked   = map[string]bool{}
)

// modelOptions 返回某个供应商在菜单里可选的模型。
func modelOptions(name string, p Profile) []string {
	var list []string
	if len(p.Models) > 0 {
		list = slices.Clone(p.Models)
	} else {
		modelCacheMu.Lock()
		list = slices.Clone(modelCache[name])
		modelCacheMu.Unlock()
	}
	if p.Model != "" && !slices.Contains(list, p.Model) {
		list = append([]string{p.Model}, list...)
	}
	return list
}

// fetchModels 问 /models，返回模型 id（按名字排序）。
func fetchModels(ctx context.Context, p Profile, key string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(p.BaseURL, "/")+"/models", nil)
	if err != nil {
		return nil, err
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var body struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(body.Data))
	for _, d := range body.Data {
		if d.ID != "" {
			ids = append(ids, d.ID)
		}
	}
	slices.Sort(ids)
	return ids, nil
}

// refreshModelLists 在后台给没配 models 的供应商查一次 /models，查到后回调 done（刷新菜单）。
func refreshModelLists(cfg Config, done func()) {
	for name, p := range cfg.Profiles {
		if len(p.Models) > 0 {
			continue
		}
		modelCacheMu.Lock()
		asked := modelAsked[name]
		modelAsked[name] = true
		modelCacheMu.Unlock()
		if asked {
			continue
		}
		key := apiKey(name, p)
		go func(name string, p Profile) {
			ids, err := fetchModels(context.Background(), p, key)
			if err != nil || len(ids) == 0 {
				log.Printf("[lingo] %s 的 /models 没查到（%v），菜单里只显示当前模型", name, err)
				modelCacheMu.Lock()
				modelAsked[name] = false // 下次重新载入配置时再试（比如刚填了 Key）
				modelCacheMu.Unlock()
				return
			}
			modelCacheMu.Lock()
			modelCache[name] = ids
			modelCacheMu.Unlock()
			log.Printf("[lingo] %s 的 /models 查到 %d 个模型", name, len(ids))
			if done != nil {
				done()
			}
		}(name, p)
	}
}
