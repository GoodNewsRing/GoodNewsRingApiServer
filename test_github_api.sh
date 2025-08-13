#!/bin/bash

# GitHub仓库信息抓取模块测试脚本

BASE_URL="http://localhost:58306/api"
TOKEN=""

# 颜色定义
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m' # No Color

# 打印函数
print_header() {
    echo -e "${YELLOW}=== $1 ===${NC}"
}

print_success() {
    echo -e "${GREEN}✓ $1${NC}"
}

print_error() {
    echo -e "${RED}✗ $1${NC}"
}

# 获取JWT token
get_token() {
    echo "请输入JWT token (如果没有，请先登录获取):"
    read -r TOKEN
    if [ -z "$TOKEN" ]; then
        echo "Token不能为空"
        exit 1
    fi
}

# 测试GitHub仓库信息抓取
test_fetch_repo() {
    print_header "测试GitHub仓库信息抓取"
    
    local repo_url="https://github.com/gin-gonic/gin"
    local response
    
    response=$(curl -s -X POST "$BASE_URL/github/fetch" \
        -H "Authorization: Bearer $TOKEN" \
        -H "Content-Type: application/json" \
        -d "{\"repo_url\": \"$repo_url\"}")
    
    if echo "$response" | grep -q '"id"'; then
        print_success "GitHub仓库信息抓取成功"
        echo "响应: $response" | jq '.'
    else
        print_error "GitHub仓库信息抓取失败"
        echo "响应: $response"
    fi
}

# 测试强制刷新仓库信息
test_refresh_repo() {
    print_header "测试强制刷新仓库信息"
    
    local repo_url="https://github.com/gin-gonic/gin"
    local response
    
    response=$(curl -s -X POST "$BASE_URL/github/refresh" \
        -H "Authorization: Bearer $TOKEN" \
        -H "Content-Type: application/json" \
        -d "{\"repo_url\": \"$repo_url\"}")
    
    if echo "$response" | grep -q '"id"'; then
        print_success "强制刷新仓库信息成功"
        echo "响应: $response" | jq '.'
    else
        print_error "强制刷新仓库信息失败"
        echo "响应: $response"
    fi
}

# 测试批量抓取仓库信息
test_batch_fetch() {
    print_header "测试批量抓取仓库信息"
    
    local response
    
    response=$(curl -s -X POST "$BASE_URL/github/batch-fetch" \
        -H "Authorization: Bearer $TOKEN" \
        -H "Content-Type: application/json" \
        -d '{
            "repo_urls": [
                "https://github.com/gin-gonic/gin",
                "https://github.com/gorilla/mux",
                "https://github.com/labstack/echo"
            ]
        }')
    
    if echo "$response" | grep -q '"repos"'; then
        print_success "批量抓取仓库信息成功"
        echo "响应: $response" | jq '.'
    else
        print_error "批量抓取仓库信息失败"
        echo "响应: $response"
    fi
}

# 测试根据完整名称获取仓库信息
test_get_repo_by_name() {
    print_header "测试根据完整名称获取仓库信息"
    
    local full_name="gin-gonic/gin"
    local response
    
    response=$(curl -s -X GET "$BASE_URL/github/repos/$full_name" \
        -H "Authorization: Bearer $TOKEN")
    
    if echo "$response" | grep -q '"id"'; then
        print_success "根据完整名称获取仓库信息成功"
        echo "响应: $response" | jq '.'
    else
        print_error "根据完整名称获取仓库信息失败"
        echo "响应: $response"
    fi
}

# 测试触发仓库更新事件
test_trigger_update() {
    print_header "测试触发仓库更新事件"
    
    local repo_url="https://github.com/gin-gonic/gin"
    local response
    
    response=$(curl -s -X POST "$BASE_URL/github/trigger-update" \
        -H "Authorization: Bearer $TOKEN" \
        -H "Content-Type: application/json" \
        -d "{\"repo_url\": \"$repo_url\"}")
    
    if echo "$response" | grep -q '"message"'; then
        print_success "触发仓库更新事件成功"
        echo "响应: $response" | jq '.'
    else
        print_error "触发仓库更新事件失败"
        echo "响应: $response"
    fi
}

# 测试大屏事件相关API
test_screen_events() {
    print_header "测试大屏事件API"
    
    # 假设产品ID为1
    local product_id=1
    local response
    
    # 获取未读事件
    echo "获取未读事件..."
    response=$(curl -s -X GET "$BASE_URL/products/$product_id/events/unread" \
        -H "Authorization: Bearer $TOKEN")
    
    if echo "$response" | grep -q '"events"'; then
        print_success "获取未读事件成功"
        echo "响应: $response" | jq '.'
    else
        print_error "获取未读事件失败"
        echo "响应: $response"
    fi
    
    # 获取最近事件
    echo "获取最近事件..."
    response=$(curl -s -X GET "$BASE_URL/products/$product_id/events/recent?limit=10" \
        -H "Authorization: Bearer $TOKEN")
    
    if echo "$response" | grep -q '"events"'; then
        print_success "获取最近事件成功"
        echo "响应: $response" | jq '.'
    else
        print_error "获取最近事件失败"
        echo "响应: $response"
    fi
    
    # 获取事件统计
    echo "获取事件统计..."
    response=$(curl -s -X GET "$BASE_URL/products/$product_id/events/stats?days=7" \
        -H "Authorization: Bearer $TOKEN")
    
    if echo "$response" | grep -q '"stats"'; then
        print_success "获取事件统计成功"
        echo "响应: $response" | jq '.'
    else
        print_error "获取事件统计失败"
        echo "响应: $response"
    fi
}

# 创建测试事件
test_create_test_event() {
    print_header "创建测试事件"
    
    local product_id=1
    local response
    
    response=$(curl -s -X POST "$BASE_URL/products/$product_id/events/test" \
        -H "Authorization: Bearer $TOKEN" \
        -H "Content-Type: application/json" \
        -d '{
            "metric_id": 1,
            "event_type": "github_star",
            "old_value": 100,
            "new_value": 150,
            "audio_file": ""
        }')
    
    if echo "$response" | grep -q '"message"'; then
        print_success "创建测试事件成功"
        echo "响应: $response" | jq '.'
    else
        print_error "创建测试事件失败"
        echo "响应: $response"
    fi
}

# 主函数
main() {
    echo "GitHub仓库信息抓取模块测试"
    echo "================================"
    
    # 检查依赖
    if ! command -v curl &> /dev/null; then
        print_error "curl 未安装"
        exit 1
    fi
    
    if ! command -v jq &> /dev/null; then
        echo "警告: jq 未安装，JSON响应将不会格式化"
    fi
    
    # 获取token
    get_token
    
    # 运行测试
    test_fetch_repo
    echo
    test_refresh_repo
    echo
    test_batch_fetch
    echo
    test_get_repo_by_name
    echo
    test_trigger_update
    echo
    test_screen_events
    echo
    test_create_test_event
    
    echo
    print_header "测试完成"
}

# 运行主函数
main "$@"
