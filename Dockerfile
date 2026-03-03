# 后端独立 Dockerfile for GoodNewsRingApiServer
# 多阶段构建：构建阶段 + 运行阶段

# 阶段1: 构建Go应用
FROM golang:1.24-alpine AS builder

WORKDIR /app

# 安装必要工具（仅保留 git，避免构建阶段安装重依赖导致超时）
RUN apk add --no-cache git

# 设置Go代理和环境变量
ENV GOPROXY=https://goproxy.cn,direct
ENV GO111MODULE=on
ENV CGO_ENABLED=0

# 复制go mod文件并下载依赖
COPY go.mod go.sum ./
RUN go mod download

# 复制源码
COPY . .

# 构建应用
RUN go build -ldflags="-s -w" -o goodnewsring-api cmd/server/main.go
RUN go build -ldflags="-s -w" -o migrate cmd/migrate/main.go

# 阶段2: 运行时镜像
FROM alpine:latest

# 安装运行时依赖
RUN apk add --no-cache \
    ca-certificates \
    tzdata \
    wget \
    && rm -rf /var/cache/apk/*

# 设置时区
ENV TZ=Asia/Shanghai

# 创建应用用户
RUN addgroup -g 1001 -S appgroup && \
    adduser -u 1001 -S appuser -G appgroup

# 创建应用目录
WORKDIR /app

# 从构建阶段复制二进制文件
COPY --from=builder /app/goodnewsring-api ./
COPY --from=builder /app/migrate ./

# 复制配置文件目录（如果存在）
COPY --from=builder /app/config ./config/

# 创建必要的目录
RUN mkdir -p /app/data /app/logs /app/audio && \
    chown -R appuser:appgroup /app

# 切换到非root用户
USER appuser

# 暴露端口
EXPOSE 58306

# 健康检查
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD wget --no-verbose --tries=1 --spider http://localhost:58306/health || exit 1

# 启动应用
CMD ["./goodnewsring-api"]
