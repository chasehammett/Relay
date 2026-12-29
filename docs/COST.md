# Cost and efficiency

relay spends tokens in three places: planning and judging, which a strong model does; building, which a cheap model can do; and the conversation inside each agent call, which grows with every tool result. This page is what relay does about each, and how to plug in cheaper inference.

## What relay does for you

| Saving | How | Where |
| --- | --- | --- |
| **Prompt caching on frontier APIs** | An `anthropic` agent marks the tools and the conversation so far for Anthropic's prompt cache. Each turn then pays a tenth of the input price for what it repeats (less on the newest models), and a quarter more once to write the new part. In `TestAnthropicPromptCache` a two-turn call costs 71% less. | `markCache` in `anthropic.go` |
| **Cached tokens priced right everywhere** | OpenAI, OpenRouter, vLLM, Groq and DeepSeek cache repeated prefixes on their own and report it. relay reads `cached_tokens`, `cache_write_tokens` and `prompt_cache_hit_tokens`, and prices them at `price_cached_in_per_mtok`. The ledger records `cached_tokens` per call. | `usage.go` |
| **Prompts sized to the model** | A station's prompt (playbook, earlier documents, diff, feedback) fits in half of the agent's `context_tokens`. On a 32K local model it went from about 129,000 characters to 47,700. Diffs are shortened per file, so every changed file stays in view. | `prompt_budget.go`, `TestStationPromptFitsTheModelsWindow` |
| **Fixed text first** | Every station prompt starts with the playbook and the rules, and ends with the item. A local server with prefix caching (vLLM, SGLang) reuses the start across items. | `stagePrompt` in `stages.go` |
| **Judges read, they do not work** | Planners and verifiers get read-only tools. Claude Code runs them in plan mode and Codex in a read-only sandbox (`read_only_args`), so a judge never spends turns editing. | [HARNESS.md](HARNESS.md#what-it-does) |
| **Fix inside the call** | The gates run inside a worker's call before it may finish, so most broken attempts are fixed in the same conversation instead of costing a new attempt. | [HARNESS.md](HARNESS.md#what-it-does) |
| **One agent first, the team on evidence** | With `solo_first`, round 1 skips the planner: one worker takes the whole goal, the gates run inside its call, and the verifier checks the merged result as usual. Only if its work landed and the verifier refused it does the planner plan round 2 for the team, seeing the code as it is and the verifier's reasons; a solo worker that never got through the gates ends the run, since the same workers repeated that failure in measured runs. On three small Go bugs it solved all 45 runs at 41% to 87% of full relay's cost (see [benchmark results](benchmark-results/README.md)). | `firstPlan` and `teamTakesOver` in `planner.go` |
| **Cheap first, strong on evidence** | A station's `cascade` gives the first visit to the cheapest model and a rework to the next. A worker `pool` spreads tasks, and `by_difficulty` sends only hard tasks to the strong model. | [FACTORY.md](FACTORY.md#the-blueprint) |
| **Let the results pick** | `relay tune` makes the worker the cheapest agent per resolved task that is not significantly worse than the strongest. | [USAGE.md](USAGE.md#let-the-results-pick-the-routing) |
| **Limits** | `budget_usd` is checked after every model turn, counting calls still in flight. `max_concurrency` keeps a local server's batch full without queueing past it. | [DESIGN.md](DESIGN.md#configuration-reference) |

## Cheaper inference

Any server that speaks the OpenAI Chat Completions API is an `openai` agent: set `base_url`, `model_id`, and `api_key_env` to the variable that holds the key. relay never reads keys from `relay.json`. [`examples/configs/cheap-inference.json`](../examples/configs/cheap-inference.json) puts several on one line: a local model builds, hosted open models take overflow and hard tasks, and Claude plans and verifies.

| Provider | `base_url` | Key variable | Prompt caching |
| --- | --- | --- | --- |
| Ollama (your machine) | `http://localhost:11434/v1` | none | free; set `context_tokens`, see [FACTORY.md](FACTORY.md#models-on-your-own-hardware) |
| vLLM or SGLang (your GPU) | `http://<host>:8000/v1` | none | prefix caching on the server |
| [DeepSeek](https://api-docs.deepseek.com/guides/kv_cache) | `https://api.deepseek.com/v1` | `DEEPSEEK_API_KEY` | on by default; reported as `prompt_cache_hit_tokens` |
| [OpenRouter](https://openrouter.ai/docs/guides/best-practices/prompt-caching) | `https://openrouter.ai/api/v1` | `OPENROUTER_API_KEY` | on supported models; reported in `prompt_tokens_details` |
| [Groq](https://console.groq.com/docs/openai) | `https://api.groq.com/openai/v1` | `GROQ_API_KEY` | |
| Together AI | `https://api.together.xyz/v1` | `TOGETHER_API_KEY` | |
| Fireworks AI | `https://api.fireworks.ai/inference/v1` | `FIREWORKS_API_KEY` | |
| [DeepInfra](https://docs.deepinfra.com/chat/overview) | `https://api.deepinfra.com/v1/openai` | `DEEPINFRA_TOKEN` | |
| [Cerebras](https://inference-docs.cerebras.ai/openai) | `https://api.cerebras.ai/v1` | `CEREBRAS_API_KEY` | |
| Amazon Bedrock | a `bedrock` agent | AWS credentials | |
| Anthropic | an `anthropic` agent | `ANTHROPIC_API_KEY` | relay turns it on |

Prices change often, so relay ships none for hosted models. Copy each model's input, output and cached-input prices per million tokens from the provider's pricing page into `price_in_per_mtok`, `price_out_per_mtok` and `price_cached_in_per_mtok`. Until you do, the agent's calls count as $0 against `budget_usd`, and `relay doctor` warns about it. A local server needs no prices. For an `anthropic` agent, relay applies Anthropic's published cache-read rate for the model unless you set `price_cached_in_per_mtok`.

## Measure it

- **Per call.** `ledger.jsonl` in each run has tokens, cached tokens, cost and duration.
- **Per item and station.** The Stats page.
- **Per resolved task.** `relay eval` reports cost per resolved task for each solver on the same tasks. That is the number that says whether a cheaper line is really cheaper.

## Settings

| key | default | meaning |
| --- | --- | --- |
| `price_in_per_mtok`, `price_out_per_mtok` | none | price per million input and output tokens |
| `price_cached_in_per_mtok` | input price (`openai`); Anthropic's published rate (`anthropic`) | price of an input token served from the cache |
| `prompt_cache` | on for Anthropic's API, off for other servers | mark `anthropic` requests for the prompt cache |
| `context_tokens` | 32768 (`openai`), 200000 (`anthropic`), 128000 (`bedrock`) | the model's window; sizes prompts and compaction |
| `read_only_args` | none | flags for a CLI agent's read-only calls, e.g. `["--permission-mode", "plan"]` |
| `solo_first` | off | one worker tries the whole goal before any planning; the team takes over only if it does not pass (needs `max_rounds` of 2 or more) |
| `team_after_failed_solo` | off | let the team take over even when the solo worker never got a change through the gates. Off because on the private app benchmark a team of the same workers rescued 0 of 6 such runs and spent half the run's money; the team still takes over when solo's work landed and the verifier refused it |
| `extra_body` | none | extra request fields for an `openai` agent, such as pinning OpenRouter to one host |
