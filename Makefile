BINARY_NAME=shipwave-exampleApp

build:
	@echo "Building shipwave-example..."
	@go build -o tmp/${BINARY_NAME} ./cmd
	@echo "shipwave-example built!"

run: build
	@echo "Starting shipwave-example..."
	@./tmp/${BINARY_NAME} &
	@echo "shipwave-example started!"

clean:
	@echo "Cleaning..."
	@go clean
	@rm tmp/${BINARY_NAME}
	@echo "Cleaned!"

test:
	@echo "Testing..."
	@go test ./...
	@echo "Done!"

# The checks of the CI (.github/workflows/ci.yml), to run before a push:
#   make lint  gofmt, go vet and modernize, the analyzer behind the hints of
#              gopls (it leaves out the generated .pb.go of the gRPC code)
#   make vuln  govulncheck: the known vulnerabilities the code reaches, in Go
#              and in the dependencies
#   make ci    both, then the tests with the race detector (the tests of the
#              repositories run on databases in containers: they need Docker)
# The tools are installed in tmp/tools, at the versions below.
TOOLS = $(CURDIR)/tmp/tools
MODERNIZE = golang.org/x/tools/go/analysis/passes/modernize/cmd/modernize@v0.53.0
GOVULNCHECK = golang.org/x/vuln/cmd/govulncheck@v1.11.0

.PHONY: lint vuln ci
lint:
	@test -z "$$(gofmt -l .)" || { echo "not gofmt-formatted:"; gofmt -l .; exit 1; }
	@go vet ./...
	@GOBIN=$(TOOLS) go install $(MODERNIZE)
	@out=$$($(TOOLS)/modernize ./... 2>&1); status=$$?; \
	if [ $$status -ne 0 ] && [ $$status -ne 3 ]; then echo "$$out"; exit $$status; fi; \
	hints=$$(echo "$$out" | grep -v '\.pb\.go:'); \
	if [ -n "$$hints" ]; then echo "$$hints"; exit 1; fi
	@echo "lint ok"

vuln:
	@GOBIN=$(TOOLS) go install $(GOVULNCHECK)
	@$(TOOLS)/govulncheck ./...

ci: lint vuln
	go test -race -count=1 ./...

start: run

stop:
	@echo "Stopping shipwave-example..."
	@-pkill -SIGTERM -f "./tmp/${BINARY_NAME}"
	@echo "Stopped shipwave-example!"

restart: stop start

start_compose:
	docker compose up -d

stop_compose:
	docker compose down

# The images of the app and of its migrations (Dockerfile and
# Dockerfile.migrate), tagged with VERSION: the tag of the commit, when there
# is one. A module go.mod replaces with a local folder is out of the reach of
# the build: the dependencies are vendored for it, then removed.
#   make docker-build VERSION=v1.2.0
IMAGE ?= shipwave-example
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: docker-build start_compose_app stop_compose_app
docker-build:
	@set -e; vendored=""; \
	if grep -Eq '=> *(\.|/)' go.mod && [ ! -d vendor ]; then go mod vendor; vendored=1; fi; \
	trap 'if [ -n "$$vendored" ]; then rm -rf vendor; fi' EXIT; \
	docker build --build-arg VERSION=$(VERSION) -t $(IMAGE):$(VERSION) .; \
	docker build -f Dockerfile.migrate -t $(IMAGE)-migrate:$(VERSION) .
	@echo "built $(IMAGE):$(VERSION) and $(IMAGE)-migrate:$(VERSION)"

# The app in a container, with the services of docker-compose.yml (its app
# profile): the migrations run first, then the app, on http://localhost:4000
start_compose_app: docker-build
	IMAGE=$(IMAGE) VERSION=$(VERSION) docker compose --profile app up -d

stop_compose_app:
	docker compose --profile app down

# A load test of the app, with k6, on a stack of its own (loadtest/): the
# images of make docker-build, with the settings of production
# (deploy/k8s/config.env), in a compose project apart from that of
# docker compose up, so the data of the development is never touched.
# SCENARIO is a script of loadtest/k6; RATES, the requests a second of each
# step, of STEP seconds (empty, the steps of the scenario). It fails when a step has a p99 over P99_MS or more
# than MAX_ERROR_RATE of failures (5xx, no response). The summary is printed
# and written to loadtest/results. The numbers compare a version with the
# next on the same machine: k6 and the app share its CPUs.
#   make load SCENARIO=smoke RATES=50,100,200 STEP=30
# The scenarios of the auth, login, read and refresh, log in the users of
# loadtest/seed/users.sql, which the stack adds after the migrations.
# make load-down removes the stack and its volumes.
SCENARIO ?= smoke
RATES ?=
STEP ?= 30
P99_MS ?= 500
MAX_ERROR_RATE ?= 0.01
LOAD_APP_CPUS ?= 2
LOAD = IMAGE=$(IMAGE) VERSION=$(VERSION) LOAD_APP_CPUS=$(LOAD_APP_CPUS) \
	docker compose -p shipwave-example-load -f docker-compose.yml -f loadtest/compose.yaml

.PHONY: load load-down
load: docker-build
	@test -f loadtest/k6/$(SCENARIO).js || { echo "loadtest/k6/$(SCENARIO).js is missing: SCENARIO is a script of loadtest/k6"; exit 1; }
	@mkdir -p loadtest/results
	$(LOAD) --profile app up -d --wait app
	@SCENARIO=$(SCENARIO) RATES=$(RATES) STEP=$(STEP) P99_MS=$(P99_MS) MAX_ERROR_RATE=$(MAX_ERROR_RATE) \
		LOAD_USER=$$(id -u):$$(id -g) $(LOAD) --profile app --profile load run --rm k6 run --quiet /scripts/$(SCENARIO).js

load-down:
	$(LOAD) --profile app --profile load down -v --remove-orphans

# The app on the Kubernetes of the current context of kubectl (deploy/k8s),
# with the images IMAGE:VERSION of make docker-build, pushed to a registry
# the cluster pulls from:
#   make k8s-deploy IMAGE=ghcr.io/acme/shipwave-example VERSION=v1.2.0
# k8s-migrate runs the Job of the migrations and waits for it. It fails on a
# failed migration, and at once on a pod that cannot start, such as one whose
# image cannot be pulled (ImagePullBackOff): it deletes that Job, which would
# wait for its deadline. k8s-deploy runs it, then rolls the app out and waits
# for its pods to be ready. The overlays with the images are written in
# tmp/k8s.
K8S = deploy/k8s
K8S_TIMEOUT ?= 5m

.PHONY: k8s-migrate k8s-deploy k8s-delete
k8s-migrate:
	@for f in $(K8S)/secrets.env $(K8S)/migrate/secrets.env; do \
		test -f $$f || { echo "$$f is missing: copy $$f.example and fill it in"; exit 1; }; \
	done
	@mkdir -p tmp/k8s/migrate
	@printf 'resources:\n  - ../../../$(K8S)/migrate\nimages:\n  - name: shipwave-example-migrate\n    newName: $(IMAGE)-migrate\n    newTag: $(VERSION)\n' > tmp/k8s/migrate/kustomization.yaml
	kubectl delete job shipwave-example-migrate --ignore-not-found --wait
	kubectl apply -k tmp/k8s/migrate
	@echo "waiting for the migrations..."; \
	while :; do \
		state=$$(kubectl get job shipwave-example-migrate -o jsonpath='{.status.conditions[?(@.status=="True")].type}'); \
		case "$$state" in \
			*Complete*) kubectl logs job/shipwave-example-migrate; break;; \
			*Failed*) kubectl logs job/shipwave-example-migrate; echo "the migrations failed"; exit 1;; \
		esac; \
		waiting=$$(kubectl get pods -l job-name=shipwave-example-migrate -o jsonpath='{.items[*].status.containerStatuses[*].state.waiting.reason}'); \
		case "$$waiting" in \
			*ImagePullBackOff*|*InvalidImageName*|*CreateContainerConfigError*) \
				kubectl get pods -l job-name=shipwave-example-migrate -o jsonpath='{range .items[*].status.containerStatuses[*]}{.image}: {.state.waiting.reason}: {.state.waiting.message}{"\n"}{end}'; \
				echo "the migrations cannot start: the pod of the Job is waiting on $$waiting"; \
				kubectl delete job shipwave-example-migrate --wait=false; exit 1;; \
		esac; \
		sleep 2; \
	done

k8s-deploy: k8s-migrate
	@mkdir -p tmp/k8s/app
	@printf 'resources:\n  - ../../../$(K8S)\nimages:\n  - name: shipwave-example\n    newName: $(IMAGE)\n    newTag: $(VERSION)\n' > tmp/k8s/app/kustomization.yaml
	kubectl apply -k tmp/k8s/app
	kubectl rollout status deployment/shipwave-example --timeout=$(K8S_TIMEOUT)

# k8s-delete removes the app and its migrations: all that has their label
k8s-delete:
	kubectl delete deployment,service,poddisruptionbudget,job,configmap,secret -l app.kubernetes.io/part-of=shipwave-example

# The roles of the users, such as the first admin. They run the roles command
# of the app (go run ./cmd roles), on the database of .env:
#   make grant EMAIL=john@example.com ROLE=admin
#   make revoke EMAIL=john@example.com ROLE=admin
#   make roles EMAIL=john@example.com
.PHONY: grant revoke roles
grant:
	@go run ./cmd roles grant "$(EMAIL)" "$(ROLE)"

revoke:
	@go run ./cmd roles revoke "$(EMAIL)" "$(ROLE)"

roles:
	@go run ./cmd roles list "$(EMAIL)"

# proto generates the Go code of the gRPC contracts in proto/. Each .proto goes
# to internal/framework/grpc/<its folder without slashes>: proto/users/v1/users.proto
# becomes the package internal/framework/grpc/usersv1, whatever its go_package.
# Needs protoc, protoc-gen-go and protoc-gen-go-grpc (see "Generating the gRPC code"
# in the shipwave guide).
MODULE=github.com/tiagocosta/shipwave-example
PROTO_FILES=$(shell cd proto && find . -name '*.proto' | sed 's|^\./||' | sort)

.PHONY: proto
proto:
	@if [ -z "$(PROTO_FILES)" ]; then echo "no .proto file in proto/"; exit 1; fi
	@opts=""; for f in $(PROTO_FILES); do \
		pkg=$(MODULE)/internal/framework/grpc/$$(dirname $$f | tr -d '/'); \
		opts="$$opts --go_opt=M$$f=$$pkg --go-grpc_opt=M$$f=$$pkg"; \
	done; \
	protoc --proto_path=proto \
		--go_out=. --go_opt=module=$(MODULE) \
		--go-grpc_out=. --go-grpc_opt=module=$(MODULE) \
		$$opts $(PROTO_FILES)
	@echo "gRPC code generated in internal/framework/grpc"
