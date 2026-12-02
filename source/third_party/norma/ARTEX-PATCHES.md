# ARTEX local dependency

Base: github.com/Autumn-27/norma v0.4.3 (Go module cache copy). Upstream did not
include a license file in this release; the existing THIRD_PARTY_LICENSES.txt
notice in the ARTEX distribution records that fact. No license is invented here.

Local changes preserve MCP image content over stdio and HTTP, add inline image
blocks to the neutral message model, and encode screenshots for Anthropic,
OpenAI Chat Completions and OpenAI Responses. Text-only request formats remain
unchanged. Chat Completions tool images become a user image message after all
tool responses, with the originating tool-call ID. No base64 is truncated as text.

The local web_search tool also includes the ARTEX SearXNG JSON API provider,
including configurable instance URLs and the local default http://127.0.0.1:8080.

Remove the replace directive only after upstream provides equivalent support.
