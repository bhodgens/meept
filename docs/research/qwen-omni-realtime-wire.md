# Qwen-Omni Realtime Wire Contract (DashScope) — FROZEN-BY-RESEARCH-QWEN

> Research leaf 00b (GATE, A1) for the 20261128-voice-omni-leg plan tree.
> **Every event/field name, model id, URL, and rate below is a verbatim quote
> from official Alibaba Cloud Model Studio (help.aliyun.com/en/model-studio)
> documentation with the source URL cited.** Retrieval date: **2026-11-29**
> (all URLs fetched live on this date). Region assumption: **China (Beijing)**
> is the primary region throughout; Singapore variants are quoted where the
> docs give them. Per-region API keys: "Supported regions: China (Beijing),
> Singapore. Each region requires its own API key."
> (https://help.aliyun.com/en/model-studio/realtime)
>
> Branch 05/03 codes ONLY against this document. This doc says NOTHING about
> Gemini; leaf 00's `CONTRACT_FROZEN` is untouched. This doc feeds the
> separate `CONTRACT_FROZEN_QWEN` mark in master.md.

## Sources (all help.aliyun.com/en/model-studio, retrieved 2026-11-29)

| Short name | URL |
|---|---|
| [realtime] | https://help.aliyun.com/en/model-studio/realtime |
| [ws-access] | https://help.aliyun.com/en/model-studio/omni-realtime-websocket-access |
| [client-events] | https://help.aliyun.com/en/model-studio/client-events |
| [server-events] | https://help.aliyun.com/en/model-studio/server-events |
| [clone-guide] | https://help.aliyun.com/en/model-studio/qwen-omni-voice-cloning-user-guide |
| [clone-api] | https://help.aliyun.com/en/model-studio/qwen-omni-voice-cloning |
| [voice-list] | https://www.alibabacloud.com/help/en/model-studio/omni-voice-list (official Alibaba Cloud Model Studio mirror of the voice list page; same content family as help.aliyun.com) |

In-repo prior measurement: `docs/research/2026-10-28-uptractor-unified-speech-to-speech.md:14-16` —
"Qwen3-Omni-30B-A3B fully local: ~145.7s time-to-first-audio; only the cloud
DashScope Realtime API (~702ms) is fast." (repo's own latency anchor.)

---

## 1. Endpoint + auth

### Endpoint URL format (workspace-specific domain REQUIRED for 3.8)

From [ws-access] §Addresses and Authentication:

> WebSocket`wss://WorkspaceId.cn-beijing.maas.aliyuncs.com/api-ws/v1/realtime?model=qwen3.8-omni-flash-realtime`
>
> `qwen3.8-omni-flash-realtime` must use the workspace–specific domain name.
> Older models may continue to use their original domains: Beijing uses
> `wss://dashscope.aliyuncs.com`, and Singapore uses
> `wss://dashscope-intl.aliyuncs.com`. For details, see Python SDK.

Singapore form (same page):

> - China (Beijing) `wss://{WorkspaceId}.cn-beijing.maas.aliyuncs.com/api-ws/v1/realtime?model=qwen3.5-omni-plus-realtime`
> - Singapore `wss://{WorkspaceId}.ap-southeast-1.maas.aliyuncs.com/api-ws/v1/realtime?model=qwen3.5-omni-plus-realtime`

From [realtime] §Connection prerequisites:

> | Endpoint | China (Beijing) region: `wss://WorkspaceId.cn-beijing.maas.aliyuncs.com/api-ws/v1/realtime` Replace `WorkspaceId` with your actual workspace ID. |
> | Query parameter | Use the `model` query parameter to specify the model. Example: `?model=qwen3.8-omni-flash-realtime` |

### Auth header (handshake)

From [realtime]:

> | Request header | Use a Bearer token for authentication: `Authorization: Bearer DASHSCOPE_API_KEY` `DASHSCOPE_API_KEY` is the API key from Model Studio. |

From [ws-access]:

> Set `Authorization: Bearer <API_KEY>` in the WebSocket handshake request
> header. Replace the workspace ID and the actual model name; do not place
> long-term API keys in browsers or mobile apps.
>
> An optional `user-agent` request header is used to identify the client.
> General WebSocket integration documentation also lists
> `X-DashScope-WorkSpace` (workspace ID) and `X-DashScope-DataInspection`
> (data compliance check configuration), which are used as required by the
> model.
>
> For instructions on generating temporary API keys and their permissions,
> see Generate Temporary API Key.

### Q-O7 auth conventions vs the repo

- Env name: `DASHSCOPE_API_KEY` (quoted above from [realtime]). This is the
  `apiKey: "${DASHSCOPE_API_KEY}"` expansion to mirror in a future
  `config/models.json5` provider row, e.g. the style of the existing
  `"google"` row (config/models.json5:581) / `"openai"` row (:569). **The row
  itself is branch 04/02 + 05 implementation work, not this leaf.** Proposed
  shape (OUR-DEFINED row skeleton, wire values above are vendor-quoted):

  ```json5
  "dashscope": {
    "baseUrl": "https://{WorkspaceId}.cn-beijing.maas.aliyuncs.com",
    "apiKey": "${DASHSCOPE_API_KEY}",
    "models": { /* qwen entries — added by 04/02+05, not this leaf */ }
  }
  ```

- Region/workspace requirement: `qwen3.8-omni-flash-realtime` REQUIRES the
  workspace-specific domain (`{WorkspaceId}.cn-beijing.maas.aliyuncs.com`
  Beijing / `.ap-southeast-1.` Singapore) — quoted above from [ws-access].
  The C-O2 keys-line `omni_base_url` value must therefore carry the full
  workspace WSS URL including `?model=<model>`.
- Key safety: "Long-term API keys are stored on the server and should not be
  placed in browsers or mobile applications." ([ws-access] §Scope) — matches
  the repo's dev-key invariant (never ship key material client-side).

## 2. Session configuration

### Flow

From [ws-access] §Session Configuration:

> Send `session.update` after establishing the connection and receiving
> `session.created`. Send input only after receiving `session.updated`
> confirmation; handle errors via `error` events.

From [client-events] §session.update:

> The server validates the parameters you send. If validation succeeds, it
> returns the complete updated session configuration in `session.updated`.
> If validation fails, it returns an `error` event.
>
> For Qwen3.8-Omni-Flash-Realtime, `session` is required when updating a
> session. The total input token limit is 196608, calculated using the same
> rules as Qwen3.5-Omni-Realtime.

### Field-level warning (3.8 vs 3.5 — do NOT mix)

From [ws-access]:

> The following examples correspond to `qwen3.8-omni-flash-realtime`; other
> versions should use the configurations from their respective event
> references, without mixing field levels.

### Example `session.update` (3.8, verbatim from [ws-access])

```json
{
  "type": "session.update",
  "session": {
    "modalities": ["text", "audio"],
    "voice": "Tina",
    "turn_detection": { "type": "server_vad" }
  }
}
```

### `modalities` values ([client-events] §session.update → `modalities`)

> `modalities` array(optional)
>
> The model output modalities. Valid values:
>
> - ["text"]
>
> Text only.
> - ["text","audio"] (default)
>
> Text and audio.

(The [server-events] §error example shows audio-only is invalid:
"Invalid modalities: ['audio']. Supported combinations are: ['text'] and
['audio', 'text'].")

### `voice` selection + default

From [client-events] §session.update → `voice`:

> `voice` string(optional)
>
> The voice for the model's audio output. For supported voices, see Voice list.
>
> Default voices:
>
> - Qwen3.8-Omni-Flash-Realtime: `Tina`
> - Qwen3.5-Omni-Realtime series model: `Tina`
> - qwen3-omni-flash-realtime-2025-09-15: `Cherry`

3.8 nested-voice field precedence ([client-events] §session.update →
`audio` → output):

> For Qwen3.8-Omni-Flash-Realtime, the output voice defaults to `Tina`. See
> the voice list for available voices and their `voice` values.
> `session.voice` remains available for existing integrations. For new
> integrations, use `session.audio.output.voice`. If both fields are set,
> the audio output uses the voice specified by `session.audio.output.voice`.

From [realtime] §Voices and voice cloning:

> Voices and voice cloning: The default voice is `Tina`. See the voice list
> for available voices and previews, and Voice cloning for using a custom
> voice.

Default `session.created` payload for 3.8 in Beijing ([server-events]
§session.created example — note `interrupt_response: true`,
`create_response: true`, `prefix_padding_ms: 300`):

```json
{
    "event_id": "event_QQubXbhHMyXmKaSuE6PQ8",
    "type": "session.created",
    "session": {
        "input_audio_format": "pcm",
        "input_audio_transcription": { "model": "qwen3-asr-flash-realtime" },
        "id": "sess_MjEctgJ4ziXPEioCzSSvK",
        "object": "realtime.session",
        "modalities": ["text", "audio"],
        "turn_detection": {
            "type": "server_vad",
            "silence_duration_ms": 800,
            "interrupt_response": true,
            "create_response": true,
            "threshold": 0.5,
            "prefix_padding_ms": 300
        },
        "model": "qwen3.8-omni-flash-realtime",
        "voice": "Tina",
        "output_audio_format": "pcm"
    }
}
```

## 3. Audio in

From [client-events] §session.update → `audio` → `input` → `format`:

> `format` object(optional)
>
> Input format and sample rate. Configure these while the session is IDLE,
> before sending the first audio segment. They cannot change after audio
> input starts.
>
> For `qwen3.5-omni-plus-realtime` and `qwen3.5-omni-flash-realtime`:
> `pcm` (default, mono 16-bit raw PCM) or `wav` (mono 16-bit PCM in a WAV
> container). Multichannel input for Qwen3.8-Omni-Flash-Realtime requires
> `pcm`, which is the default.

> `sample_rate` integer(optional)
>
> For `qwen3.5-omni-plus-realtime` and `qwen3.5-omni-flash-realtime`:
> `8000`, `16000` (default), `24000`, or `48000` Hz. Multichannel input for
> Qwen3.8-Omni-Flash-Realtime requires 16000 Hz, which is the default.

> `sample_format` string(optional)
>
> PCM sample format. Only `s16le` is supported; default: `s16le`.

> `channels` integer(optional)
>
> Input channel count: `1` (default), `2`, or `4`. Two-channel and
> four-channel spatial audio use twice the input tokens of ordinary audio.

> `packing` string(optional)
>
> Sample packing. Only `interleaved` is supported; default: `interleaved`.

> `channel_layout` string(optional)
>
> Default depends on `channels`: `mono` for one channel, `raw_mic_array`
> for two, and `foa_ambix` for four. An explicit value must match
> `channels`.

> Multichannel input requires PCM, 16000 Hz, s16le, and interleaved
> samples. Omitted fields use their defaults; supplied fields must have
> valid types and values. Do not send `null` instead of omitting a field.

Legacy compat fields ([client-events]):

> `input_audio_format` string(optional)
>
> A legacy compatibility field. For new integrations, use
> `audio.input.format` to configure both the input format and sample rate.

### Append event

From [client-events] §input_audio_buffer.append:

> ## input_audio_buffer.append
>
> For WebSocket access, appends audio bytes to the input audio buffer.
>
> `audio` string(required)
>
> The Base64-encoded audio data.

```json
{
    "event_id": "event_B4o9RHSTWobB5OQdEHLTo",
    "type": "input_audio_buffer.append",
    "audio": "UklGR..."
}
```

### C-O6 check: child's 16k s16le mono 640B/20ms framing passes WITHOUT resampling

- 16000 Hz = the documented default; `s16le` = the only supported sample
  format and its default; mono `channels: 1` = default. The child's native
  mic framing therefore maps onto the defaults directly — the adapter can
  send `session.audio.input.format` explicitly
  (`{"type":"pcm","sample_rate":16000,"sample_format":"s16le","channels":1,"packing":"interleaved","channel_layout":"mono"}`,
  the exact shape used in [realtime]'s Manual-mode quickstart) and forward
  frames unchanged.
- Chunk size: the docs impose no per-append chunk-size constraint; the
  official quickstart sends 3200-byte (100 ms @16k s16le mono) chunks
  ([realtime]: `for offset in range(0, len(audio), 3200)`), the SDK example
  reads 3200-byte frames (`mic.read(3200, ...)`). The child's 640-byte/20 ms
  framing is a client-side batching choice; each `input_audio_buffer.append`
  just carries whatever bytes the client batches. No vendor-side reframing
  needed.

## 4. Audio out — Q-O3

From [client-events] §session.update → `audio` → output:

> `format` object(optional)
>
> Output format and sample rate. Configure these at the start of the
> session, before audio interaction begins.
>
> For `qwen3.5-omni-plus-realtime` and `qwen3.5-omni-flash-realtime`:
> `pcm` (default, mono 16-bit raw PCM) or `wav` (mono 16-bit PCM in a WAV
> container).
>
> For `qwen3.5-omni-plus-realtime` and `qwen3.5-omni-flash-realtime`:
> `8000`, `16000`, `24000` (default), or `48000` Hz.

From [server-events] §session.created → `output_audio_format`:

> `output_audio_format` string
>
> Output audio format. Only `pcm` is supported (24 kHz sample rate).

From [realtime] quickstart (3.8, Manual mode):

> Text is printed to the terminal; audio is saved to `reply.pcm` (24 kHz
> PCM, not a WAV file).

and the output config in the quickstart `session.update`:

```python
"output": {
    "voice": "longanlingxin",
    "format": {"type": "pcm", "sample_rate": 24000},
},
```

and the WAV conversion step: `target.setframerate(24000)`.

**VERDICT basis (Q-O3):** output = Base64 PCM delivered via
`response.audio.delta`, default 24000 Hz, 16-bit little-endian, mono.
NOT assumed from Gemini — independently pinned here at 24000 Hz
(both happen to be 24k; the adapters' `NegotiatedOutputRate()` must come
from each vendor's own contract, not a shared constant).

Delivery event ([server-events] §response.audio.delta):

> ## response.audio.delta
>
> For WebSocket access, the server returns this event when the output
> modalities include audio and the model incrementally generates new audio
> data.
>
> `delta` — Incremental audio data, Base64-encoded.

```json
{
  "event_id": "event_B1osWMZBtrEQbiIwW0qHQ",
  "type": "response.audio.delta",
  "response_id": "resp_P79OOMs8LnrXVpiIHUCKR",
  "item_id": "item_OFaPGtzfWCPyGzxnuEX9i",
  "output_index": 0,
  "content_index": 0,
  "delta": "{base64 audio}"
}
```

Completion: `response.audio.done` — "Returned when the output modality
includes audio and the model finishes generating audio data. > Also returned
if the response is interrupted, incomplete, or canceled." ([server-events])

## 5. Turn detection / VAD

From [client-events] §session.update → `turn_detection`:

> `turn_detection` object(optional)
>
> Voice activity detection (VAD) configuration. When you first configure
> the session, omitting this field enables VAD with the default parameters.
> Set it to `null` to disable VAD and trigger model responses manually from
> the client.
>
> The VAD type. Valid values:
>
> - `server_vad` (default): Detects end of speech based on acoustic features.
> - `semantic_vad`: Detects end of speech based on semantic validity,
>   filtering out backchannels and background noise. Supported by
>   Qwen3.8-Omni-Flash-Realtime and the Qwen3.5-Omni-Realtime series.
> - `semantic_vad_ec`: Semantic validity detection for customer service and
>   business scenarios. Compared with `semantic_vad`, this mode detects user
>   speech more readily to interrupt the model response, while still
>   filtering out meaningless sounds such as background noise. Supported by
>   the Qwen3.8-Omni-Flash-Realtime series.

From [realtime] overview:

> - Turn detection: Supports `semantic_vad`, which filters out backchannel
>   speech and background noise to reduce false turn detection.

Tunables ([client-events]):

> `threshold` float(optional) — The VAD sensitivity. ... Valid range:
> `[-1.0, 1.0]`. Default: 0.5.
>
> `silence_duration_ms` integer(optional) — The minimum silence duration
> after speech ends, in milliseconds. ... Default: 800. Valid range:
> [200, 6000].
>
> `idle_timeout_ms` integer(optional) — The idle timeout in milliseconds.
> After the server finishes audio playback and the user remains silent
> beyond this duration (no `speech.started` triggered), the model
> proactively generates a response to prompt the user to continue the
> conversation based on the current context. ... Valid range: [5000, 30000].

Note ([server-events] §session.created): `idle_timeout_ms` is "Returned only
in `server_vad` mode with `qwen3.5-omni-plus-realtime` or
`qwen3.5-omni-flash-realtime` models" — i.e. a 3.5-series field, not 3.8.

### VAD-mode event sequence (verbatim from [ws-access] §Interaction flow → VAD mode)

> To enable VAD mode, set the `session.turn_detection.type` parameter of the
> client event to `"server_vad"`. In this mode, the server performs Voice
> Activity Detection (VAD) on incoming audio and responds when it detects
> speech. This mode is the default and is designed for scenarios where the
> client continuously sends audio to the server.
>
> - The server sends the `input_audio_buffer.speech_started` event when it
>   detects the start of speech.
> - The client can append audio to the buffer at any time by sending an
>   `input_audio_buffer.append` event.
> - The server sends the `input_audio_buffer.speech_stopped` event when it
>   detects the end of speech.
> - The server commits the input audio buffer by sending an
>   `input_audio_buffer.committed` event.
> - The server sends a `conversation.item.created` event, which contains the
>   user message item created from the audio buffer.

### Manual mode (verbatim from [ws-access])

> To enable Manual mode, set the `session.turn_detection` parameter of the
> client event to null. In this mode, the client requests a server response
> by explicitly sending `input_audio_buffer.commit` and `response.create`
> events. This mode is suitable for push-to-talk scenarios, such as sending
> voice messages in chat applications.

([client-events] §input_audio_buffer.commit adds: "Committing the buffer
does not trigger a model response. The server replies with an
`input_audio_buffer.committed` event." and "If the buffer is empty, the
server returns an error.")

## 6. Interruption semantics

Three verbatim facts compose the barge-in story:

1. Automatic stop is session-config gated — default `session.created`
   carries `"interrupt_response": true` inside `turn_detection`
   ([server-events] §session.created example, quoted in §2 above).
   `semantic_vad_ec` strengthens it ([client-events]): "Compared with
   `semantic_vad`, this mode detects user speech more readily to interrupt
   the model response".
2. Explicit client cancel exists — [client-events] §response.cancel:

   > ## response.cancel
   >
   > Send this event to cancel an ongoing response. If no response is in
   > progress, the server returns an error.

3. The server-side flush signal is the terminal audio/text events, not a
   dedicated "interrupted" event — [server-events] §response.audio.done and
   §response.text.done each state:

   > Also returned if the response is interrupted, incomplete, or canceled.

   There is **no** dedicated server event whose type means "your pending
   audio was discarded due to barge-in" in [server-events]'s event list
   (full H2 list verified 2026-11-29: error, session.created,
   session.updated, input_audio_buffer.speech_started/.speech_stopped/
   .committed/.cleared, conversation.item.created,
   conversation.item.input_audio_transcription.delta/.completed/.failed,
   response.created, response.done, response.text.delta/.done,
   response.audio.delta/.done, response.audio_transcript.delta/.done,
   response.function_call_arguments.delta/.done,
   response.output_item.added/.done, response.content_part.added/.done,
   MCP events, MCP conversation items).

The official client example composes these into barge-in handling
([realtime] WebSocket Python example):

```python
async def handle_interruption(self):
    """Handle a user interruption of the current response."""
    if not self._is_responding:
        return
    # 1. Cancel the current response.
    if self._current_response_id:
        await self.cancel_response()
    ...
elif event_type == "input_audio_buffer.speech_started":
    print("Speech start detected")
    if self._is_responding:
        print("Handling interruption")
        await self.handle_interruption()
```

and the WebRTC example comments "Clear playback buffer when user starts
speaking (voice interruption)" on `input_audio_buffer.speech_started`
([realtime]).

**Adapter recipe (frozen):** on `input_audio_buffer.speech_started` while a
response is active → flush local playback, send `response.cancel`, emit
C-O1 `interrupted`. Map C-O1 `Interrupt()` → client `response.cancel`.

## 7. Transcription events — Q-O4

### Input (user) transcription

Fixed ASR model ([client-events] §session.update → input transcription):

> The value is fixed to `qwen3-asr-flash-realtime`. Set
> `{"model":"qwen3-asr-flash-realtime"}` to enable transcription; the model
> value cannot be changed.

From [realtime] §What if I do not receive an ASR transcript?:

> 1. Input transcription configuration: In the DashScope Python SDK,
>    `update_session` defaults `enable_input_audio_transcription` to `True`.
>    Setting it to `False` sends `input_audio_transcription: null` in the
>    session configuration. For direct WebSocket access or a WebRTC
>    DataChannel that sends session configuration, check
>    `session.update.session.input_audio_transcription` against the input
>    audio transcription configuration. `enable_input_audio_transcription`
>    is an SDK argument, not a top-level `session.update` field.

(i.e. default ON; over raw WebSocket set `session.input_audio_transcription`
to `{"model":"qwen3-asr-flash-realtime"}`, or `null` to disable —
[client-events]: "Input audio transcription configuration. Set to `null` to
disable it.")

Events ([server-events]):

> ## conversation.item.input_audio_transcription.delta
>
> Sent frequently while the user is speaking when input audio transcription
> is enabled. Provides real-time intermediate transcription results.
> Concatenate `text` + `stash` for the most complete sentence preview at
> any point.

Fields: `text` — "Confirmed text prefix — the portion the model has
finalized and will not change." `stash` — "Preliminary text suffix — a
temporary draft following the confirmed portion, subject to revision."
Plus `language` and `emotion` ("Valid values: `neutral`, `happy`, `sad`,
`angry`, `surprised`, `disgusted`, `fearful`").

```json
{
    "event_id": "event_C7jzoeSFuiwOZS6tR14yx",
    "type": "conversation.item.input_audio_transcription.delta",
    "item_id": "item_ThVYhLHOdeXb4bBSvzSFF",
    "content_index": 0,
    "text": "",
    "stash": "How is the weather today?",
    "language": "en",
    "emotion": "neutral",
    "obfuscation": "ABEXGYmxdmc97u"
}
```

> ## conversation.item.input_audio_transcription.completed
>
> Indicates that the user's audio has been transcribed by the built-in
> speech recognition model (`qwen3-asr-flash-realtime`). Not configurable.
>
> > The transcribed text from the speech recognition model may differ from
> > the interpretation generated by the Qwen-Omni-Realtime model. The
> > transcription is for reference only.

Field: `transcript` — "The transcribed text."

> ## conversation.item.input_audio_transcription.failed
>
> Its `error.code`, `error.message`, and `error.param` fields provide the
> error details. ([realtime] §What if I do not receive an ASR transcript?, item 2)

### Output (assistant) transcription

([server-events]):

> ## response.audio_transcript.delta
>
> Returned when the output modality includes audio and the model generates
> new `response.audio_transcript.delta` transcript text incrementally.
> ... `delta` — The incremental text.

> ## response.audio_transcript.done
>
> Returned as a `response.audio_transcript.done` event when the output
> modality includes audio and the model completes the audio transcript.
> ... `transcript` — The full transcription text.

Text-only output path ([server-events]): `response.text.delta` /
`response.text.done` ("Returned when the output modality is text-only and
the model finishes generating text").

**Q-O4 basis:** input-side is delta (text+stash preview) + completed final,
enabled by default; output-side is delta + done, always on when the audio
modality is present. Maps to C-O9 user rows (delta→interim,
completed→final) and assistant rows.

## 8. Function calling — Q-O6

### Tool definition ([client-events] §session.update → `tools`)

> `tools` array(optional)
>
> A list of tool definitions. The model decides whether to call a tool
> based on user input. For Qwen3.8-Omni-Flash-Realtime, Function Calling
> and MCP tools can be configured in the same session. Array elements are
> distinguished by `type`; `tools` and `enable_search` cannot both be
> enabled.

Function tool fields: `type` "Must be `function`."; `function.name`
("The function name, matching the actual function name, such as
`get_current_weather` or `get_current_time`."); `function.description`;
`function.parameters` (`object` with `properties`, `required`).

Incompatibility ([client-events]): "> tools and enable_search are
incompatible. Do not enable both at the same time."

### Round-trip, VAD mode (verbatim from [ws-access] §Function Calling flow)

> In VAD mode, when a response requires the client to execute a Function
> Calling tool, use this flow:
>
> - After detecting the end of speech and generating a response, the server
>   determines that a tool call is required.
> - The server sends a `response.function_call_arguments.delta` event,
>   which contains incremental data for the tool call arguments.
> - The server sends a `response.function_call_arguments.done` event to
>   indicate that all tool call arguments have been sent.
> - The client executes the tool call and obtains the result.
> - The client sends a `conversation.item.create` event that contains the
>   tool call result.
> - The client sends a `response.create` event to trigger a response based
>   on the tool call result.

### Round-trip, Manual mode (verbatim from [ws-access])

> - After the client sends a `response.create` event, the server generates
>   a response and detects that a tool call is required.
> - The server sends a `response.function_call_arguments.delta` event, ...
> - The server sends a `response.function_call_arguments.done` event to
>   indicate that the transfer of tool call arguments is complete.
> - The client executes the tool call and obtains the result.
> - The client sends the tool call result using a `conversation.item.create`
>   event.
> - The client sends a `response.create` event to trigger the model to
>   generate the final response.
> - The server generates a response based on the tool call result and sends
>   it to the client using `response.audio.delta` or `response.text.delta`
>   events.

### Event payload shapes ([server-events])

> ## response.function_call_arguments.delta
>
> Returned as the model streams function call arguments. Concatenate the
> `delta` fields in order to build the argument string. The complete
> content is provided in the subsequent `response.function_call_arguments.done`
> event.

```json
{
    "event_id": "event_SlKoJyEbPEqLq14DSM1u5",
    "type": "response.function_call_arguments.delta",
    "response_id": "resp_JnTOsWXlFhKcFohZbtfz6",
    "item_id": "item_Rhcms7CauTNsQprV5S4Hr",
    "output_index": 0,
    "call_id": "call_2be200f4cafe419b9530dd",
    "delta": " {\"location\": \"Beijing\"}"
}
```

> ## response.function_call_arguments.done
>
> Indicates that function call arguments are fully generated. The
> `arguments` field contains the complete argument string. Use the
> `arguments` from this event — not the concatenated `delta` results — to
> parse and call the local function.

Fields include `call_id` ("The unique ID for this function invocation."),
`name` ("The name of the function that was called."), `arguments`
("Complete function call arguments as a JSON string.").

### Tool result item ([client-events] §conversation.item.create)

> Send this event to create a conversation item, either a Function Calling
> result or, for Qwen3.8-Omni-Flash-Realtime, an MCP approval response.

> The conversation item type:
>
> - `function_call_output`: A Function Calling result. Run the tool
>   locally, return its result with this type, then send `response.create`.
> - `mcp_approval_response`: An MCP approval response for
>   Qwen3.8-Omni-Flash-Realtime. ...

> `call_id` string(conditionally required)
>
> Required only for `function_call_output`. Use the `call_id` returned in
> `response.function_call_arguments.done`.
>
> `output` string(conditionally required)
>
> Required only for `function_call_output`. The tool function execution
> result.

```json
{
    "event_id": "event_55099cddb51b4f208cb95d1a994eef80",
    "type": "conversation.item.create",
    "item": {
        "id": "item_2a80d7682b4e473c9c2154da135041e9",
        "type": "function_call_output",
        "call_id": "call_62c24725afdb4c2680ac54",
        "output": "The weather in Beijing today is changing from haze to clear, with a temperature of 4/-4°C and a light breeze."
    }
}
```

### Mid-VAD interleaving (Q-O6)

The docs sequence tool calls strictly AFTER end of speech — "After
detecting the end of speech and generating a response, the server
determines that a tool call is required" ([ws-access], quoted above). There
is no documented path where a tool call fires while the user is mid-utterance
under server VAD; the tool round-trip therefore does not compete with
turn-taking mid-speech, but it DOES occupy the response slot: the tool
result turn is a fresh `response.create` after the tool result item is
committed. MCP (server-executed) is the alternative route with its own
event tree (`mcp_list_tools.in_progress` / `mcp_list_tools.completed` /
`response.mcp_call.in_progress` / `response.mcp_call.completed` /
`response.mcp_call.failed`) — see [ws-access] §MCP tool calls.

### Tool-call cancellation

No function-calling cancellation event exists in [server-events]'s event
list (verified H2 list, §6 above). The only cancellation surface is the
generic client `response.cancel`; for MCP, "Approval rejection or timeout
directly triggers `response.mcp_call.failed` without executing the tool"
([ws-access]). **C-O1 `EventToolCallCancelled` has NO vendor-native
equivalent on the Qwen function-calling path** — a semantic gap recorded in
§11 below.

## 9. Session lifecycle — Q-O5

From [realtime] §Session duration and context limits:

> `qwen3.8-omni-flash-realtime` supports up to 196608 total input tokens.
> Input length is calculated using the same rules as Qwen3.5-Omni-Realtime.
>
> - If the combined token count of the conversation history and the current
>   turn exceeds the maximum input length, the server automatically
>   truncates the history and continues the conversation. Text and tool
>   results also count toward the input length.
> - If the current turn alone exceeds the maximum input length, the server
>   returns an error.
> - A single WebSocket session can last up to 120 minutes. The connection
>   closes automatically at this limit.
> - The model retains conversation history up to the following turn and
>   duration limits. When exceeded, the oldest history is discarded. Max
>   duration is the cumulative audio or video (image frame) duration
>   retained in context. It is not the duration of the entire session.

| Model | Audio max turns | Video max turns | Audio max duration | Video max duration |
| --- | --- | --- | --- | --- |
| qwen3.8-omni-flash-realtime | 100 turns | 50 turns | 600 seconds | 240 seconds |
| qwen3.5-omni-plus-realtime | 100 turns | 50 turns | 600 seconds | 240 seconds |
| qwen3.5-omni-flash-realtime | 80 turns | 50 turns | 480 seconds | 120 seconds |

Closing behavior ([realtime] §End a session):

> Close the connection at the end of a conversation. For WebSocket access,
> call `close()`. ... Leaving the same session open causes its context to
> continue accumulating.
>
> When `close()` is called immediately after connecting, before any
> interaction, closing the WebSocket can take about 5–10 seconds. The
> server must finish audio stream handling, context caching, and inference
> resource initialization before responding to the close request. Run
> `close()` asynchronously to avoid blocking the main flow.

Error surface: the generic `error` event ([server-events] §error) with
`error.type` / `error.code` / `error.message` / `error.param`
("The parameter associated with the error, such as `session.modalities`").
Handshake failures: "When a handshake fails, verify the domain name, region,
workspace, API Key, model name, and model activation status and
permissions." ([ws-access] §Error Handling)

**GoAway / resume:** NONE of [realtime], [ws-access], [client-events],
[server-events] documents a go-away warning, resumption token, or
session-resume mechanism for WebSocket access (verified 2026-11-29 by
full-page search of all four pages). The 120-minute cap closes the
connection WITHOUT warning; server-side auto-truncation is the only
context-management mechanism, and it is intra-session. On reconnect the
client starts a fresh `session.created` and must rebuild any desired
history itself (there is no documented client-side history-replay event on
the client-events page — its full event list is §session.update,
§response.create, §response.cancel, §input_audio_buffer.append/.commit/
.clear, §input_image_buffer.append, §conversation.item.create; no
history-injection event).

## 10. Voice cloning — Q-O1 (OWNER-DECISION GATE)

### Enrollment API

From [clone-api] §Service endpoint:

> #### China (Beijing)
>
> `POST https://{WorkspaceId}.cn-beijing.maas.aliyuncs.com/api/v1/services/audio/tts/customization`
>
> #### Singapore
>
> `POST https://{WorkspaceId}.ap-southeast-1.maas.aliyuncs.com/api/v1/services/audio/tts/customization`

From [clone-api] §Request body:

> `model` string— Required
>
> Set to `qwen-voice-enrollment`.

> `target_model` string— Required for creation
>
> The model that will use the voice. It must match the model used in
> subsequent synthesis or conversation calls; otherwise, the call fails.
>
> Qwen-Omni, Qwen-Omni-Realtime: The omni model:
>
> - qwen3.8-omni-flash-realtime
> - qwen3.5-omni-plus-realtime
> - qwen3.5-omni-flash-realtime
> - qwen3.5-omni-plus
> - qwen3.5-omni-flash

> `voice_clone_mode` string— Conditionally required
>
> Voice cloning mode. Required when using the qwen3.8-omni series models;
> if not specified, it defaults to the qwen3.5-omni talker system instruct
> mode (backward compatible with legacy services).
>
> Valid values:
>
> - `normal`: Normal mode
> - `dialect`: Dialect mode
> - `crosslingual`: Cross-language mode

> `preferred_name` string— Required for creation
>
> Qwen-Omni, Qwen-Omni-Realtime: Assign a recognizable name to the voice
> (only digits, uppercase and lowercase letters, and underscores are
> allowed; maximum 16 characters).
>
> > This keyword will appear in the cloned voice name; for example, if the
> > keyword is "guanyu," the final voice name will be
> > "qwen-omni-vc-guanyu-voice-20250812105009984-838b."

### The realtime hookup — the Q-O1 evidence

From [clone-api] §Response body:

> — Returned for creation
>
> Qwen-Omni, Qwen-Omni-Realtime: The voice name, **which can be used as the
> `voice` parameter in subsequent Omni API calls.**

From [clone-guide] §Quick start → 1. Workflow:

> Voice cloning follows a "create first, then use" workflow:
>
> 1. Create a voice
>
> Call the Create a voice API and upload an audio clip. The system analyzes
> the audio and creates a custom cloned voice. You must specify
> `target_model` in this step to declare which omni model will drive the
> voice.
>
> 2. Use the voice in a conversation
>
> **Call the Omni API (realtime or non-realtime) and pass in the voice
> obtained in the previous step.** The omni model specified in this step
> must match the `target_model` from the previous step.

From [clone-guide] §3. End-to-end example → Realtime (official guide code,
clones the voice then opens the realtime WebSocket and passes it as the
session voice):

```python
DEFAULT_TARGET_MODEL = "qwen3.8-omni-flash-realtime"  # Must be the same model for cloning and conversation
...
url = "wss://{WorkspaceId}.cn-beijing.maas.aliyuncs.com/api-ws/v1/realtime"
...
# Step 1: Clone a voice
voice = create_voice(VOICE_FILE_PATH)
print(f"Voice cloning complete. Voice: {voice}")

# Step 2: Start a real-time conversation with the cloned voice
...
conv.update_session(
    output_modalities=[MultiModality.AUDIO, MultiModality.TEXT],
    voice=voice  # Use the cloned voice
)
```

Key principle, same page: "The `target_model` specified during cloning must
match the model in the subsequent Omni API call. Otherwise, synthesis
fails."

### Audio requirements for the clone reference ([clone-guide] §Audio requirements)

> | Supported formats | WAV (16-bit), MP3, M4A |
> | Duration | 10 to 20 seconds recommended. Maximum: 60 seconds. |
> | File size | < 10 MB |
> | Sample rate | >= 24 kHz |
> | Channels | Mono |
> | Content | The audio must contain at least 3 seconds of continuous, clear speech with no background sounds. ... |

### Quota / billing ([clone-guide])

> Total limit: 1,000 voices per account.
>
> Auto-cleanup: Voices unused for one year are automatically deleted.
>
> - Voice cloning: billed at CNY 0.01/voice. Failed creations are not billed.
> - Conversation with a cloned voice: Billed by token usage for model
>   invocation.

### Q-O1 analysis (why not PARTIAL)

The docs answer all three legs of the question with verbatim text:
(1) the enrollment API explicitly lists `qwen3.8-omni-flash-realtime` as a
legal `target_model`; (2) the create response returns `output.voice`
"which can be used as the `voice` parameter in subsequent Omni API calls";
(3) the official user guide's Realtime example passes the cloned voice
straight into `update_session(voice=...)` on the realtime WebSocket.

**Critical caveat the branch MUST respect (this is the only nuance):**
`vc_ce7d47c6` — the repo's existing qwen3-TTS clone id
(internal/voice/AGENTS.md:29, "The clone reference still resolves
server-side by voice id (`vc_ce7d47c6`)") — is an artifact of the
qwen3-TTS/CosyVoice clone lane, NOT of the qwen-voice-enrollment omni
enrollment API. The realtime voice must be a voice created via
`qwen-voice-enrollment` with `target_model=qwen3.8-omni-flash-realtime`
(voice-name shape "qwen-omni-vc-<name>-voice-..."); passing `vc_ce7d47c6`
as the realtime `voice` value is NOT documented anywhere and is not frozen
by this doc. The clone must be RE-ENROLLED through the omni enrollment API
using the same reference audio before a realtime session can speak with it.

## 11. Decisions (Q-O1..Q-O7)

### Q-O1 — Can a DashScope-enrolled CLONE voice be used as the `voice` value in a REALTIME omni session?

**VERDICT: YES**

Strongest quotes:
- [clone-guide] §Quick start: "**Call the Omni API (realtime or
  non-realtime) and pass in the voice obtained in the previous step.** The
  omni model specified in this step must match the `target_model` from the
  previous step."
- [clone-api] §Response body: "The voice name, which can be used as the
  `voice` parameter in subsequent Omni API calls."
- [clone-guide] Realtime end-to-end example: clones via
  `target_model="qwen3.8-omni-flash-realtime"`, then
  `conv.update_session(..., voice=voice)` on
  `wss://{WorkspaceId}.cn-beijing.maas.aliyuncs.com/api-ws/v1/realtime`.

Route for leaf 05/03: **UNBLOCKED** — with the §10 caveat: the realtime
voice id must come from a `qwen-voice-enrollment` enrollment whose
`target_model` equals the realtime model id; `vc_ce7d47c6` does not carry
over. Leaf 05/03 must include an enrollment step (or an operator-provisioned
`qwen-omni-vc-*` voice id in config). This is not one of the three park
options — none of (a) preset voice, (b) hybrid clone via `vc_ce7d47c6`,
(c) Gemini-only — is selected; the native clone path is real and frozen
here. If the owner prefers `vc_ce7d47c6` specifically (same reference audio,
server-side cached), options (a)/(b)/(c) remain on the table as an OWNER
preference, but they are NOT forced by the protocol.

### Q-O2 — Mid-session text-turn append with explicit roles (C-O1 `AppendTurn(role,text,interrupt)` equivalent)?

**VERDICT: NO (as documented)**

Strongest quote — [client-events] §conversation.item.create:

> Send this event to create a conversation item, **either a Function Calling
> result or, for Qwen3.8-Omni-Flash-Realtime, an MCP approval response.**

and its item-type enumeration:

> The conversation item type:
>
> - `function_call_output`: A Function Calling result. ...
> - `mcp_approval_response`: An MCP approval response for
>   Qwen3.8-Omni-Flash-Realtime. ...

The complete [client-events] event list (verified 2026-11-29) contains no
client event that appends a user/assistant text message mid-session; the
only user-utterance creation paths documented are `input_audio_buffer.append`
(+ commit) and the image buffer. **Gap → graceful degradation:** the C-O1
`AppendTurn`/paraphrase path is NOT expressible on Qwen's frozen surface;
the Qwen adapter must return `ErrUnsupported` for text-turn append (or the
orchestrator amends C-O1 to scope AppendTurn to Gemini only). Director
paraphrase injection on a Qwen leg is therefore unsupported until Alibaba
documents a message-item create event.

### Q-O3 — Output audio rate + encoding?

**VERDICT: YES** — PCM 24000 Hz default, 16-bit, mono, Base64 in
`response.audio.delta`.

Strongest quote — [server-events] §session.created:

> `output_audio_format` string
>
> Output audio format. Only `pcm` is supported (24 kHz sample rate).

plus [realtime] quickstart: "audio is saved to `reply.pcm` (24 kHz PCM, not
a WAV file)" with `"format": {"type": "pcm", "sample_rate": 24000}`.
(Selectable 8000/16000/24000/48000 per the 3.5-series `audio.output.format`
doc line, quoted in §4; 24000 is the default and the rate used throughout
the official 3.8 examples.)

### Q-O4 — Server-side transcription events: names, delta-vs-final, default?

**VERDICT: YES** — named, both sides, delta+final, input-side on by default.

Strongest quotes — [server-events]:
- "## conversation.item.input_audio_transcription.delta — Sent frequently
  while the user is speaking when input audio transcription is enabled.
  Provides real-time intermediate transcription results."
- "## conversation.item.input_audio_transcription.completed — Indicates that
  the user's audio has been transcribed by the built-in speech recognition
  model (`qwen3-asr-flash-realtime`)."
- [realtime]: "In the DashScope Python SDK, `update_session` defaults
  `enable_input_audio_transcription` to `True`."
- Output: `response.audio_transcript.delta` / `response.audio_transcript.done`
  ("The incremental text." / "The full transcription text.").

### Q-O5 — Session duration/token caps + reconnect semantics: goAway/resumption equivalent?

**VERDICT: PARTIAL**

Strongest quotes — [realtime] §Session duration and context limits:

> A single WebSocket session can last up to 120 minutes. The connection
> closes automatically at this limit.

> If the combined token count of the conversation history and the current
> turn exceeds the maximum input length, the server automatically truncates
> the history and continues the conversation.

The cap and auto-truncation are real; the goAway/resumption half is absent:
**no go-away warning, no resumption token, no history-replay client event**
is documented anywhere on [realtime]/[ws-access]/[client-events]/
[server-events] (verified 2026-11-29). **Gap → graceful degradation:** C-O8
`EventGoAway`/ReconnectBy is NOT implementable on Qwen — the adapter cannot
predict the 120-minute close. Branch 05 must treat the Qwen leg as
reconnect-by-rebuild: detect close, redial, fresh session, no restored
context (the daemon-side conversation state supplies continuity, same as
any new call leg).

### Q-O6 — Tool/function-calling: async support, mid-VAD-turn firing?

**VERDICT: YES (with sequencing caveat)**

Strongest quote — [ws-access] §Function Calling flow (VAD mode):

> After detecting the end of speech and generating a response, the server
> determines that a tool call is required.

followed by the full vendor-native round trip
`response.function_call_arguments.delta` →
`response.function_call_arguments.done` → client
`conversation.item.create` (`function_call_output` + `call_id` + `output`)
→ `response.create` — all quoted verbatim in §8. The C-O7 vendor-native
ToolCall route is fully expressible. Caveats: (1) tool calls fire after the
user turn completes — never mid-speech — so they serialize with turn-taking
rather than interleaving; (2) tool-call arguments must be parsed from the
`.done` event's complete `arguments` string, not concatenated deltas
("Use the `arguments` from this event — not the concatenated `delta`
results — to parse and call the local function."); (3) `tools` and
`enable_search` are mutually exclusive.

### Q-O7 — Auth conventions vs the repo + models.json5 row shape + region/workspace requirements?

**VERDICT: YES**

Strongest quotes — [realtime]: "Use a Bearer token for authentication:
`Authorization: Bearer DASHSCOPE_API_KEY` `DASHSCOPE_API_KEY` is the API key
from Model Studio." and [ws-access]: "`qwen3.8-omni-flash-realtime` must use
the workspace–specific domain name." Region: "Supported regions: China
(Beijing), Singapore. Each region requires its own API key." ([realtime]).
Env convention `DASHSCOPE_API_KEY`; proposed `dashscope` provider-row shape
in §1 (Q-O7 subsection); the row itself is 04/02+05 work.

### Mapping onto C-O1's protocol-agnostic event set (semantic gaps explicit)

| C-O1 EventKind | Qwen wire event(s) | Gap / notes |
|---|---|---|
| `ready` | `session.created` → `session.updated` | none; emit `ready` on `session.updated` |
| `audio_chunk` | `response.audio.delta` | Base64 PCM @24000 Hz; adapter decodes; `response.audio.done` closes the stream |
| `turn_start` | `input_audio_buffer.speech_started` | none |
| `interim_transcript` | `conversation.item.input_audio_transcription.delta` | preview = `text` + `stash` (confirmed + draft), Final=false |
| `turn_final` | `conversation.item.input_audio_transcription.completed` (+ `input_audio_buffer.committed` / `conversation.item.created` user item) | final text is ASR's view: "may differ from the interpretation generated by the Qwen-Omni-Realtime model" |
| `assistant_transcript` | `response.audio_transcript.delta` (Final=false) / `.done` (Final=true) | none |
| `interrupted` | `input_audio_buffer.speech_started` during active response + client `response.cancel`; server signals truncation only via `response.audio.done`/`response.text.done` "Also returned if the response is interrupted, incomplete, or canceled." | **No dedicated server interrupt-ack event** — adapter synthesizes `interrupted` from speech_started-while-responding; no vendor "canceled" echo to await |
| `tool_call` | `response.function_call_arguments.delta` / `.done` | emit on `.done` (complete `arguments` + `name` + `call_id`); result via `conversation.item.create`(`function_call_output`) + `response.create` |
| `tool_call_cancelled` | **NO vendor equivalent** (function-calling path) | **GAP** — only MCP has `response.mcp_call.failed`; adapter never emits this kind on the function-call route |
| `go_away` | **NO vendor equivalent** | **GAP** — 120-min close is silent; no resumption token; reconnect rebuilds (Q-O5) |
| `error` | `error` (with `error.type`/`code`/`message`/`param`) | none |
| AppendTurn (paraphrase) | **NO vendor equivalent** | **GAP** — Q-O2; adapter returns `ErrUnsupported` |
| SetVADMode(server) | `turn_detection: {"type":"server_vad"}` | none |
| SetVADMode(semantic) | `turn_detection: {"type":"semantic_vad"}` / `"semantic_vad_ec"` (3.8) | none |
| SetVADMode(manual) | `turn_detection: null` + `input_audio_buffer.commit` + `response.create` | none |
| Duck(muted) | **NO vendor equivalent** | expected (C-O5 machinery is caller-side); ErrUnsupported per C-O1 |

## 12. pins for C-O

Master.md, branch 05, and 04/02 use ONLY this table for Qwen wire values.

| Pin | Frozen value (verbatim source) |
|---|---|
| `omni_vendor` value (C-O2) | `qwen` (OUR-DEFINED registry key per C-O1 `Adapter.Name()`; derived from the vendor, not from docs) |
| Model id(s) | `qwen3.8-omni-flash-realtime` (primary; [realtime]: "Use Qwen3.8-Omni-Flash-Realtime for real-time audio/video conversations"); `qwen3.5-omni-plus-realtime`, `qwen3.5-omni-flash-realtime` ([ws-access] §Scope); legacy snapshot `qwen3-omni-flash-realtime-2025-09-15` ([ws-access] §Scope). NO other ids are frozen. |
| Endpoint URL (3.8, Beijing) | `wss://WorkspaceId.cn-beijing.maas.aliyuncs.com/api-ws/v1/realtime?model=qwen3.8-omni-flash-realtime` ([ws-access]) |
| Endpoint URL (3.8, Singapore) | `wss://{WorkspaceId}.ap-southeast-1.maas.aliyuncs.com/api-ws/v1/realtime?model=<model>` ([ws-access]) |
| Legacy domains (3.5/legacy only) | `wss://dashscope.aliyuncs.com` (Beijing), `wss://dashscope-intl.aliyuncs.com` (Singapore) ([ws-access]) |
| Auth header | `Authorization: Bearer <API_KEY>` on the WebSocket handshake; env convention `DASHSCOPE_API_KEY` ([realtime], [ws-access]); optional `user-agent`; `X-DashScope-WorkSpace` / `X-DashScope-DataInspection` "used as required by the model" ([ws-access]) |
| Input audio | `pcm`, `16000` Hz (default), `sample_format: s16le`, `channels: 1`, `packing: interleaved`, `channel_layout: mono`; via `input_audio_buffer.append` (Base64); config locked once audio starts ([client-events]) — child's 16k/s16le/mono framing passes with NO resampling (C-O6 ✓) |
| Output audio | `pcm` 24000 Hz default (16-bit, mono), Base64 via `response.audio.delta`; selectable 8000/16000/24000/48000 per 3.5-series doc ([server-events] §session.created: "Only `pcm` is supported (24 kHz sample rate)"; [client-events] §audio.output.format) — NOT assumed from Gemini; happens to equal 24k |
| Voice default | `Tina` (3.8 + 3.5), `Cherry` (legacy snapshot); new integrations use `session.audio.output.voice`; cloned voices per §10 ([client-events], [realtime]) |
| VAD defaults | `server_vad` (default when omitted); `threshold` 0.5 (range [-1.0, 1.0]); `silence_duration_ms` 800 (range [200, 6000]); `idle_timeout_ms` range [5000, 30000] (3.5-series only per [server-events]); `semantic_vad` / `semantic_vad_ec` (3.8); manual = `turn_detection: null` ([client-events]) |
| Session flow | connect → `session.created` → `session.update` → wait `session.updated` → then send input ([ws-access] §Session Configuration) |
| Tool round-trip names | server `response.function_call_arguments.delta` / `response.function_call_arguments.done` → client `conversation.item.create` (`item.type: function_call_output`, `call_id`, `output`) → client `response.create` ([ws-access], [client-events], [server-events]) |
| Transcription events | user: `conversation.item.input_audio_transcription.delta` (text+stash) / `.completed` (`transcript`) / `.failed`; ASR model fixed `qwen3-asr-flash-realtime`, on by default. assistant: `response.audio_transcript.delta` / `.done` ([server-events], [realtime], [client-events]) |
| Interruption | default `turn_detection.interrupt_response: true`; barge-in = `input_audio_buffer.speech_started` while responding + client `response.cancel`; truncated responses still terminate via `response.audio.done`/`response.text.done` ([server-events], [client-events]) |
| Cancel event | client `response.cancel` ("If no response is in progress, the server returns an error.") ([client-events]) |
| Commit/clear | `input_audio_buffer.commit` (+`input_audio_buffer.committed`), `input_audio_buffer.clear` (+`input_audio_buffer.cleared`) ([client-events], [server-events]) |
| Session caps | 196608 total input tokens (3.8); server auto-truncates history; current-turn-over-limit → error; 120-minute session cap, auto-close; history retention 100 audio turns / 600 s audio (3.8) ([realtime] §Session duration and context limits) |
| Reconnect/resume | NONE documented — no goAway/resumption token; rebuild on redial (§9, Q-O5) |
| Clone enrollment | `POST https://{WorkspaceId}.cn-beijing.maas.aliyuncs.com/api/v1/services/audio/tts/customization`, `model: qwen-voice-enrollment`, `input.action: create`, `target_model: qwen3.8-omni-flash-realtime`, `parameters.voice_clone_mode: normal|dialect|crosslingual`, `preferred_name` (≤16 chars); response `output.voice` (shape `qwen-omni-vc-<name>-voice-...`) usable as realtime `voice` ([clone-api], [clone-guide]) |

## Discovered issues

- **Q-O2 is the hard gap:** no documented client event appends a text
  conversation item mid-session — `conversation.item.create` is documented
  ONLY for `function_call_output` and `mcp_approval_response`. If the
  director paraphrase mode (C-O1 `AppendTurn`/`InjectText(paraphrase)`) must
  work on Qwen, either Alibaba must document a message-item event (re-verify
  at implementation time) or the Qwen adapter returns `ErrUnsupported` and
  the router never selects paraphrase outcomes on a Qwen leg. Orchestrator
  should amend master C-O1/C-O7 accordingly when marking CONTRACT_FROZEN_QWEN.
- **No `tool_call_cancelled` and no `go_away` semantics exist on Qwen** —
  both C-O1 event kinds are Gemini-only on this co-target; branch 05's
  graceful-degradation clause must state this (never emit, never wait for).
- `vc_ce7d47c6` (qwen3-TTS clone) is NOT transferable to the realtime
  session; a separate `qwen-voice-enrollment` enrollment with
  `target_model=qwen3.8-omni-flash-realtime` is required (§10 caveat). Leaf
  05/03 must add the enrollment (or config-provisioned `qwen-omni-vc-*` id)
  step explicitly.
- The voice-list page cited is the alibabacloud.com mirror of the Model
  Studio voice list (help.aliyun.com serves the same content family; the
  [realtime] page links "the voice list" without an inline stable anchor).
  Voice *values* pinned here are only `Tina`/`Cherry`/`longanlingxin`, each
  quoted from help.aliyun.com pages directly.
- Region keys differ: "The API Keys for Beijing and Singapore differ."
  ([clone-api]) — a config row must bind key+region together; the workspace
  id is embedded in the endpoint hostname, not a separate header, for the
  3.8 workspace domain.
- DASHSCOPE realtime is not yet a provider row in `config/models.json5`
  (verified 2026-11-28 per leaf brief; not re-verified here — this leaf
  writes no config). Implementation is 04/02+05's.
