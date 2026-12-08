# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

Note: the product surface is a terminal TUI (Go, Bubble Tea), keyboard-first, on a monospace character grid. "web" is the closest schema value; design within terminal constraints.

## Users

Backend developers exploring an imported OpenAPI/Swagger contract and sending requests from the terminal while building and debugging an API.

## Product Purpose

A local API workspace: import specs (files, raw URLs, Swagger UI discovery), inspect endpoints and schemas, sign in or add a credential once per environment so every request to the API carries it (each endpoint or saved request can inherit it, choose another, or send none), send requests with protected credentials, keep sanitized history, run scenarios built from endpoints, compare responses, refresh contracts. Success: a developer goes from "I have a spec" to "I sent the right request and understand the response" without friction or confusion.

## Positioning

Contract-aware, local-first, and safe by default: the spec drives the request form, credentials never live in project files, and every network destination is explicitly approved. Fully scriptable CLI alongside the TUI.

## Operating Context

Runs in a developer's terminal beside an editor. Project = `reqscope.yaml` plus `specs/`, `environments/`, `cases/`, `scenarios/`, committed to git. Secrets in OS credential storage; history in local SQLite.

## Capabilities and Constraints

- Places today: 1 Endpoints (saved requests listed under their endpoint), 2 History, 3 Scenarios; environments are chosen with `e` and managed from that picker.
- Non-negotiable in spirit, open to richer redesign: safety model (origin approvals, protected credentials, production classification), keyboard-only operation, local-first files, CLI parity.
- Contract support is deliberately partial; the UI must not imply full validation.

## Product Principles

1. Every action explains itself: the user always knows where a request will go and why something is blocked.
2. The contract leads: the spec pre-fills, the user adjusts.
3. Safety is visible, never surprising.
4. Keyboard-first, discoverable without memorising.
