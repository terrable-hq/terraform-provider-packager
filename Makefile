GORELEASER ?= goreleaser

.PHONY: build check-fmt ci ci-checks fmt release-check release-snapshot test test-acceptance test-integration test-lambda test-race test-release vet

build:
	go build -o terraform-provider-packager .

fmt:
	go fmt ./...

check-fmt:
	test -z "$$(gofmt -l .)"

test:
	go test ./...

test-race:
	go test -race ./...

vet:
	go vet ./...

test-acceptance:
	TF_ACC=1 go test ./internal/provider -run '^TestAcc' -v -timeout 10m

test-integration:
	PACKAGER_INTEGRATION=1 go test ./internal/bundle -count=1 -v

test-lambda:
	python3 -B -m unittest discover -s tests/lambda -p 'test_*.py' -v

test-release:
	python3 -B -m unittest discover -s scripts -p 'test_*.py' -v
	bash scripts/test_verify_registry.sh

ci-checks: check-fmt test-race vet build test-lambda test-release

ci: ci-checks test-integration test-acceptance

release-check:
	$(GORELEASER) check --config .goreleaser.yml

release-snapshot: release-check
	$(GORELEASER) release --snapshot --clean --skip=sign --config .goreleaser.yml
	PACKAGER_RELEASE_SNAPSHOT=1 go test ./tests/release -count=1 -v
