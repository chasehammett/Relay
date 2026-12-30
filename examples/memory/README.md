# relay memory on a host

Run [relay memory](../../docs/MEMORY.md) somewhere that is always on, so Claude, ChatGPT, Grok and Gemini can reach one memory at an address that does not change.

**Render.** [render.yaml](render.yaml) is a Blueprint for one web service with a 1 GB disk. A disk needs a paid instance (starter). In the dashboard, choose New > Blueprint, pick this repository and this file, and enter a long passphrase for `RELAY_MEMORY_PASSPHRASE` when asked. The connector address is `https://<service>.onrender.com/mcp`. Then run `relay memory connect -url https://<service>.onrender.com` on your machine for each app's steps.

**Any Docker host.** Build from the repository root and keep `/data` on a volume:

```sh
docker build -f examples/memory/Dockerfile -t relay-memory .
docker run -d -p 8787:8787 -v relay-memory:/data \
  -e RELAY_MEMORY_PASSPHRASE='a long passphrase' \
  -e RELAY_MEMORY_URL=https://memory.example.com relay-memory
```

Put it behind HTTPS (the apps refuse plain http). Back the memories up with `relay memory export`, or by copying `/data/memories.json`.
