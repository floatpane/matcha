---
title: AI Rewrite Plugin
sidebar_position: 3
---

# Setting up the AI Rewrite Plugin

This plugin sends the draft you're working on to an AI model, together with an instruction such as "make it shorter", and replaces your text with the answer. You choose the model, and it can also run on your own computer.

Unless you use a local model, *your draft is sent to the company that runs it*.

## Installing it

```bash
matcha install https://raw.githubusercontent.com/floatpane/matcha/master/plugins/ai_rewrite.lua
```

Then open the plugin in your editor:

```bash
matcha config ai_rewrite
```

At the top there are three settings: the address of the service, your API key and the name of the model. The sections below show what to enter. The plugin works with every service that has an API compatible with OpenAI's. Model names change often, so check which ones your provider has right now.

## Ollama (Local)

With Ollama, the model runs on your computer and nothing leaves it. Download a model first, for example with `ollama pull llama3`.

```lua
local API_URL       = "http://localhost:11434/v1/chat/completions"
local API_KEY       = "" -- not needed
local MODEL         = "llama3"
```

## OpenAI

Create an API key in the [OpenAI dashboard](https://platform.openai.com/api-keys).

```lua
local API_URL       = "https://api.openai.com/v1/chat/completions"
local API_KEY       = "YOUR_OPENAI_API_KEY"
local MODEL         = "gpt-4o-mini"
```

## Google Gemini

Create an API key in [Google AI Studio](https://aistudio.google.com/app/apikey).

```lua
local API_URL       = "https://generativelanguage.googleapis.com/v1beta/openai/chat/completions"
local API_KEY       = "YOUR_GEMINI_API_KEY"
local MODEL         = "gemini-1.5-flash"
```

## Anthropic Claude

For Claude, you can use [LiteLLM](https://github.com/BerriAI/litellm), a small program that translates between the two APIs. Install it and start it with your key:

```bash
pip install litellm
litellm --model claude-3-5-sonnet-20241022 --api_key YOUR_ANTHROPIC_API_KEY
```

It normally listens on port 4000. The model in the plugin has to be the one you started LiteLLM with:

```lua
local API_URL       = "http://localhost:4000/v1/chat/completions"
local API_KEY       = "" -- LiteLLM has it
local MODEL         = "claude-3-5-sonnet-20241022"
```

## Usage

Restart Matcha, write a draft and press `ctrl+r`. Type what you'd like to change, such as "make it more formal" or "fix the typos", and press `enter`. The new text replaces yours. Read it before you send it.
