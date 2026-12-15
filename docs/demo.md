# Local demo instance

Fugu ships a throwaway demo setup for trying the panel locally without touching
a real install.

> **Status:** the demo setup (`make demo`, `demo/` with Docker Compose) is
> still being built. The files under `demo/` are the source of truth; update
> this page if they change.

## Start it

Requirements: Docker with Docker Compose v2.

```bash
make demo
```

This builds Fugu, starts it with Docker Compose from `demo/`, and sets up an
admin account and some sample data. Open <http://localhost:8080> once it is up.
Login details and ports are printed at startup and set in `demo/`.

## Stop and reset

```bash
docker compose -f demo/docker-compose.yml down -v
```

`-v` deletes the demo volumes, so the next `make demo` starts fresh.

## Notes

- The demo uses well-known credentials and is **not secure**. Never expose it
  to a network you don't trust or use it for real servers.
- The demo uses the same config keys and data layout as a normal install, so
  it is also a handy place to test the [migration tooling](migration.md).
