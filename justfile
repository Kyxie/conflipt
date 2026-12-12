set shell := ["bash", "-euc"]

# List available commands.
default:
    @just --list

# Start the mock Go backend and Vite frontend with source watching.
dev:
    bash scripts/dev.sh

# Stop the development environment.
dev-down:
    docker compose -f docker-compose.dev.yml down

# Follow development logs.
logs svc="":
    docker compose -f docker-compose.dev.yml logs -f {{svc}}

# Run the Go and frontend quality checks.
verify:
    docker compose -f docker-compose.dev.yml run --rm --no-deps backend sh -ec 'go test ./... && go vet ./...'
    pnpm --dir frontend verify

# Build a local image for the current machine.
prod-build:
    docker build -t ghcr.io/kyxie/conflipt:latest .

# Start the standalone deployment and pull the image by default.
up pull="always":
    docker compose up -d --pull {{quote(pull)}}

# Stop the standalone deployment.
down:
    docker compose down

# Publish a patch release to GitHub.
release:
    bash scripts/release.sh patch

# Publish a minor release to GitHub.
minor:
    bash scripts/release.sh minor

# Publish a major release to GitHub.
major:
    bash scripts/release.sh major

# Remove project containers and development caches.
clean:
    docker compose -f docker-compose.dev.yml down --volumes
    docker compose down
