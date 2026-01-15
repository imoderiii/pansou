package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

type config struct {
	SearchAPIURL   string
	CheckAPIURL    string
	CheckPlatforms []string
	Port           string
}

func loadConfig() config {
	searchURL := os.Getenv("SEARCH_API_URL")
	if searchURL == "" {
		searchURL = "http://127.0.0.1:8888"
	}

	checkURL := os.Getenv("CHECK_API_URL")
	if checkURL == "" {
		checkURL = "http://127.0.0.1/api/v1/links/check"
	}

	platforms := os.Getenv("CHECK_PLATFORMS")
	if platforms == "" {
		platforms = "quark,uc,baidu,tianyi,pan123,pan115,xunlei,aliyun"
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "1566"
	}

	list := []string{}
	for _, item := range strings.Split(platforms, ",") {
		item = strings.TrimSpace(item)
		if item != "" {
			list = append(list, item)
		}
	}

	return config{
		SearchAPIURL:   searchURL,
		CheckAPIURL:    checkURL,
		CheckPlatforms: list,
		Port:           port,
	}
}

func main() {
	cfg := loadConfig()

	client := &http.Client{Timeout: 60 * time.Second}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/search", func(w http.ResponseWriter, r *http.Request) {
		handleSearch(w, r, cfg, client)
	})
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		handleHealth(w, r, cfg, client)
	})

	addr := ":" + cfg.Port
	log.Printf("api-ext listening on %s", addr)
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Fatalf("server error: %v", err)
	}
}

func handleSearch(w http.ResponseWriter, r *http.Request, cfg config, client *http.Client) {
	switch r.Method {
	case http.MethodGet, http.MethodPost:
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	proxyURL := cfg.SearchAPIURL + "/api/search"
	var body io.Reader
	var contentType string

	if r.Method == http.MethodGet {
		if r.URL.RawQuery != "" {
			proxyURL = proxyURL + "?" + r.URL.RawQuery
		}
	} else {
		payload, err := readOrBuildBody(r)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		body = bytes.NewReader(payload)
		contentType = r.Header.Get("Content-Type")
		if contentType == "" {
			contentType = "application/json"
		}
	}

	req, err := http.NewRequest(r.Method, proxyURL, body)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to build request")
		return
	}
	if r.Method == http.MethodPost {
		req.Header.Set("Content-Type", contentType)
	}

	resp, err := client.Do(req)
	if err != nil {
		writeJSONError(w, http.StatusServiceUnavailable, fmt.Sprintf("search api error: %v", err))
		return
	}
	defer resp.Body.Close()

	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to read search response")
		return
	}

	var searchData map[string]interface{}
	if err := json.Unmarshal(payload, &searchData); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "search api returned invalid json")
		return
	}

	filtered := filterSearchResults(searchData, client, cfg, r.Method)
	writeJSON(w, http.StatusOK, filtered)
}

func handleHealth(w http.ResponseWriter, r *http.Request, cfg config, client *http.Client) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	resp, err := client.Get(cfg.SearchAPIURL + "/api/health")
	if err != nil {
		writeJSONError(w, http.StatusServiceUnavailable, fmt.Sprintf("health api error: %v", err))
		return
	}
	defer resp.Body.Close()

	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to read health response")
		return
	}

	var data map[string]interface{}
	if err := json.Unmarshal(payload, &data); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "health api returned invalid json")
		return
	}

	writeJSON(w, http.StatusOK, data)
}

func readOrBuildBody(r *http.Request) ([]byte, error) {
	payload, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read request body")
	}

	if len(payload) == 0 {
		kw := r.URL.Query().Get("kw")
		if kw == "" {
			return nil, fmt.Errorf("missing required field: kw")
		}
		body := map[string]interface{}{
			"kw":  kw,
			"res": r.URL.Query().Get("res"),
			"src": r.URL.Query().Get("src"),
		}
		return json.Marshal(body)
	}

	return payload, nil
}

func filterSearchResults(searchData map[string]interface{}, client *http.Client, cfg config, requestType string) map[string]interface{} {
	data, ok := searchData["data"].(map[string]interface{})
	if !ok {
		return searchData
	}

	mergedByType, _ := data["merged_by_type"].(map[string]interface{})
	results, _ := data["results"].([]interface{})

	uniqueLinks := map[string]struct{}{}

	for _, linksVal := range mergedByType {
		linksSlice, ok := linksVal.([]interface{})
		if !ok {
			continue
		}
		for _, item := range linksSlice {
			linkMap, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			url, _ := linkMap["url"].(string)
			if url != "" {
				uniqueLinks[url] = struct{}{}
			}
		}
	}

	for _, resVal := range results {
		resMap, ok := resVal.(map[string]interface{})
		if !ok {
			continue
		}
		linksVal, _ := resMap["links"].([]interface{})
		for _, linkVal := range linksVal {
			linkMap, ok := linkVal.(map[string]interface{})
			if !ok {
				continue
			}
			url, _ := linkMap["url"].(string)
			if url != "" {
				uniqueLinks[url] = struct{}{}
			}
		}
	}

	if len(uniqueLinks) == 0 {
		log.Printf("%s请求：无链接需要验证，返回原始数据", requestType)
		return searchData
	}

	log.Printf("%s请求：开始验证 %d 个唯一链接", requestType, len(uniqueLinks))
	start := time.Now()

	validLinks := map[string]struct{}{}
	if err := checkLinks(uniqueLinks, client, cfg, validLinks); err != nil {
		log.Printf("%s请求：验证API错误: %v，跳过验证", requestType, err)
		for link := range uniqueLinks {
			validLinks[link] = struct{}{}
		}
	}

	originalCounts := map[string]int{}
	filteredCounts := map[string]int{}

	for netdiskType, linksVal := range mergedByType {
		linksSlice, ok := linksVal.([]interface{})
		if !ok {
			continue
		}
		originalCounts[netdiskType] += len(linksSlice)
	}

	for _, resVal := range results {
		resMap, ok := resVal.(map[string]interface{})
		if !ok {
			continue
		}
		linksVal, _ := resMap["links"].([]interface{})
		for _, linkVal := range linksVal {
			linkMap, ok := linkVal.(map[string]interface{})
			if !ok {
				continue
			}
			netdiskType, _ := linkMap["type"].(string)
			if netdiskType == "" {
				netdiskType = "unknown"
			}
			originalCounts[netdiskType]++
		}
	}

	newMerged := map[string]interface{}{}
	for netdiskType, linksVal := range mergedByType {
		linksSlice, ok := linksVal.([]interface{})
		if !ok {
			continue
		}
		filteredLinks := make([]interface{}, 0, len(linksSlice))
		for _, item := range linksSlice {
			linkMap, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			url, _ := linkMap["url"].(string)
			if url == "" {
				continue
			}
			if _, ok := validLinks[url]; ok {
				filteredLinks = append(filteredLinks, item)
			}
		}
		filteredCounts[netdiskType] = len(filteredLinks)
		if len(filteredLinks) > 0 {
			newMerged[netdiskType] = filteredLinks
		}
	}

	newResults := make([]interface{}, 0, len(results))
	for _, resVal := range results {
		resMap, ok := resVal.(map[string]interface{})
		if !ok {
			continue
		}
		linksVal, _ := resMap["links"].([]interface{})
		filteredLinks := make([]interface{}, 0, len(linksVal))
		for _, linkVal := range linksVal {
			linkMap, ok := linkVal.(map[string]interface{})
			if !ok {
				continue
			}
			url, _ := linkMap["url"].(string)
			if url == "" {
				continue
			}
			if _, ok := validLinks[url]; ok {
				filteredLinks = append(filteredLinks, linkVal)
				netdiskType, _ := linkMap["type"].(string)
				if netdiskType == "" {
					netdiskType = "unknown"
				}
				filteredCounts[netdiskType]++
			}
		}

		if len(filteredLinks) > 0 {
			resCopy := map[string]interface{}{}
			for k, v := range resMap {
				resCopy[k] = v
			}
			resCopy["links"] = filteredLinks
			newResults = append(newResults, resCopy)
		}
	}

	duration := time.Since(start)
	log.Printf("%s请求：过滤完成，耗时 %.2f秒", requestType, duration.Seconds())
	log.Printf(
		"%s请求 - 过滤前链接数: %d, 过滤后链接数: %d, 过滤掉: %d",
		requestType,
		len(uniqueLinks),
		len(validLinks),
		len(uniqueLinks)-len(validLinks),
	)

	for netdiskType, originalCount := range originalCounts {
		filteredCount := filteredCounts[netdiskType]
		log.Printf(
			"%s请求 - 网盘 %s: %d -> %d (过滤: %d)",
			requestType,
			netdiskType,
			originalCount,
			filteredCount,
			originalCount-filteredCount,
		)
	}

	newData := map[string]interface{}{
		"total":         totalCount(newResults, validLinks),
		"results":       newResults,
		"merged_by_type": newMerged,
	}

	return map[string]interface{}{
		"code":    searchData["code"],
		"message": searchData["message"],
		"data":    newData,
	}
}

func totalCount(results []interface{}, validLinks map[string]struct{}) int {
	if len(results) > 0 {
		return len(results)
	}
	return len(validLinks)
}

func checkLinks(uniqueLinks map[string]struct{}, client *http.Client, cfg config, validLinks map[string]struct{}) error {
	links := make([]string, 0, len(uniqueLinks))
	for link := range uniqueLinks {
		links = append(links, link)
	}

	payload := map[string]interface{}{
		"links":              links,
		"selected_platforms": cfg.CheckPlatforms,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequest(http.MethodPost, cfg.CheckAPIURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("check api status: %d", resp.StatusCode)
	}

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}

	var data map[string]interface{}
	if err := json.Unmarshal(respBody, &data); err != nil {
		return err
	}

	validList, _ := data["valid_links"].([]interface{})
	for _, item := range validList {
		if link, ok := item.(string); ok {
			validLinks[link] = struct{}{}
		}
	}

	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
