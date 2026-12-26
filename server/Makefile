ROOT_DIR    = $(shell pwd)
NAMESPACE   = "default"
DEPLOY_NAME = "template-single"
DOCKER_NAME = "template-single"
ADMIN_RESOURCE_PATH = "/config/public/admin/"

# 一键编译。编译web前端，并将编译后的包移动到服务端对应静态资源路径下，最后编译服务端
.PHONY: build
build:
	@rm -rf ./$(ADMIN_RESOURCE_PATH)
	@mkdir ./$(ADMIN_RESOURCE_PATH)
	@cd ../web && pnpm run build && \cp -rf ./dist/*  ../server$(ADMIN_RESOURCE_PATH)
	@cd ../server
	@echo "y" | gf build

# 通过热编译启动所有服务
.PHONY: all
all:
	gf run main.go --args "all"

.PHONY: http
http:
	gf run main.go --args "http"

.PHONY: queue
queue:
	gf run main.go --args "queue"

.PHONY: cron
cron:
	gf run main.go --args "cron"

.PHONY: auth
auth:
	gf run main.go --args "auth"

# 启动web服务
.PHONY: web
web:
	@cd ../web && pnpm run dev

# 刷新casbin权限
.PHONY: refresh
refresh:
	@go run main.go tools -m=casbin -a1=refresh

# 清理casbin权限
.PHONY: clear
clear:
	@go run main.go tools -m=casbin -a1=clear

# 运行代码质量分析工具
# https://github.com/ywanbing/golangci
.PHONY: lint
lint:
	golangci-lint run

.PHONY: killmain
killmain:
	@kill -9 $(ps -ef|grep main|grep -v grep|awk '{print $2}')

# Install/Update to the latest CLI tool.
.PHONY: cli
cli:
	@set -e; \
	wget -O gf https://github.com/gogf/gf/releases/latest/download/gf_$(shell go env GOOS)_$(shell go env GOARCH) && \
	chmod +x gf && \
	./gf install -y && \
	rm ./gf

# Check and install CLI tool.
.PHONY: cli.install
cli.install:
	@set -e; \
	gf -v > /dev/null 2>&1 || if [[ "$?" -ne "0" ]]; then \
  		echo "GoFame CLI is not installed, start proceeding auto installation..."; \
		make cli; \
	fi;

# Generate Go files for DAO/DO/Entity.
.PHONY: dao
dao: cli.install
	@gf gen dao

# Generate Go files for Service.
.PHONY: service
service: cli.install
	@gf gen service

# Build image, deploy image and yaml to current kubectl environment and make port forward to local machine.
.PHONY: start
start:
	@set -e; \
	$(MAKE) image tag=$(TAG); \
	$(MAKE) deploy TAG=$(TAG); \
	$(MAKE) port;

# Forward the deployed pod HTTP port 8000 to local port 8000 (Ctrl+C to stop).
.PHONY: port
port:
	kubectl port-forward -n $(NAMESPACE) deployment/$(DEPLOY_NAME) 8000:8000

# Build docker image directly from the repository root so the context contains
# build/hotgo and deploy/docker/*. No config.yaml, cert or runtime data is
# copied into the image (.dockerignore + Dockerfile). No implicit -p push.
# Run build.bat first to prepare build/hotgo.
# example: make image tag=v0.0.1
.PHONY: image
image:
	@set -e; \
	test -f $(ROOT_DIR)/../build/hotgo || { echo "missing build/hotgo; run build.bat first" >&2; exit 1; }; \
	cd $(ROOT_DIR)/..; \
	docker build -f deploy/docker/Dockerfile -t hotgo:$(tag) .

# Render the kustomize overlay for inspection only. No cluster changes.
# example: make kustomize.render TAG=develop
.PHONY: kustomize.render
kustomize.render:
	$(eval _TAG = $(if ${TAG}, ${TAG}, develop))
	@set -e; \
	test -d $(ROOT_DIR)/../deploy/kustomize/kustomize/overlays/${_TAG} || { echo "unknown overlay: ${_TAG}" >&2; exit 1; }; \
	mkdir -p $(ROOT_DIR)/temp/kustomize; \
	cd $(ROOT_DIR)/../deploy/kustomize/kustomize/overlays/${_TAG}; \
	kustomize build > $(ROOT_DIR)/temp/kustomize.yaml; \
	echo "rendered: $(ROOT_DIR)/temp/kustomize.yaml"

# Deploy image and yaml to current kubectl environment.
# This target performs a real apply and must only be run against an intended cluster.
.PHONY: deploy
deploy: kustomize.render
	$(eval _TAG = $(if ${TAG}, ${TAG}, develop))
	@set -e; \
	kubectl apply -f $(ROOT_DIR)/temp/kustomize.yaml; \
	kubectl patch -n $(NAMESPACE) deployment/$(DEPLOY_NAME) -p "{\"spec\":{\"template\":{\"metadata\":{\"labels\":{\"date\":\"$(shell date +%s)\"}}}}}";
