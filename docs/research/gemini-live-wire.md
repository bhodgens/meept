# Gemini Live API (BidiGenerateContent) — Frozen Wire Contract

> Plan tree: `docs/plans/20261128-voice-omni-leg/` — leaf 00 (research GATE).
> This document is the single authoritative source for Gemini Live wire
> shapes in this repo. Every field name, rate, URL, JSON key, and threshold
> below is a VERBATIM quote from official Google documentation with the
> source URL cited. Nothing here is paraphrased from memory.
>
> **Retrieval date:** 2026-11-29 (MST, UTC-07). Doc-version notes: the Live
> API is documented as **preview** ("Preview: The Live API is in preview."
> — https://aistudio.google.com/api-reference/live); the Firebase mirror
> page footer reads "Last updated 2026-11-18 UTC". Field spellings below
> are the raw-WebSocket JSON keys exactly as printed in the official docs
> (camelCase in the API-reference field tables; the SDK examples in the
> capabilities guide print snake_case config keys — both casings are quoted
> as they appear, with the wire (JSON) form preferred).
>
> Sources used (all fetched 2026-11-29):
> - https://ai.google.dev/gemini-api/docs/live (overview)
> - https://aistudio.google.com/docs/live-api/get-started-websocket
> - https://aistudio.google.com/api-reference/live (WebSockets API reference)
> - https://aistudio.google.com/docs/live-api/capabilities
> - https://aistudio.google.com/docs/live-api/session-management
> - https://aistudio.google.com/docs/live-api/best-practices
> - https://aistudio.google.com/docs/live-api/tools
> - https://aistudio.google.com/docs/live-api/thinking
> - https://firebase.google.com/docs/ai-logic/live-api/limits-and-specs
> - https://ai.google.dev/gemini-api/docs/rate-limits
> - https://aistudio.google.com/docs/pricing
> - https://aistudio.google.com/docs/models/gemini-3.8-live
> - https://aistudio.google.com/docs/models
> - https://docs.cloud.google.com/gemini-enterprise-agent-platform/models/live-api/start-manage-session (cross-check; contradictions noted in §Discovered issues)

---

## 1. Endpoint + auth

Endpoint method row (verbatim table):

> | Method | Endpoint |
> | Starting a Live session | `WSS` `/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent` Opens a stateful WebSocket session for exchanging text, audio, and video with the model. |
> | Creating an ephemeral auth token | `POST` `/v1beta/auth_tokens` Creates a token that can be used to constrain the behavior of a BidiGenerateContent session. |

— https://aistudio.google.com/api-reference/live

Full URL format with API key (verbatim):

> Authentication is handled by including your API key as a query parameter in the WebSocket URL.
>
> The endpoint format is:
>
> ```
> wss://generativelanguage.googleapis.com/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent?key=YOUR_API_KEY
> ```

— https://aistudio.google.com/docs/live-api/get-started-websocket

Ephemeral-token variant (verbatim):

> ```
> wss://generativelanguage.googleapis.com/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContentConstrained?access_token={short-lived-token}
> ```

— https://aistudio.google.com/docs/live-api/get-started-websocket

Also documented for ephemeral tokens (verbatim):

> Ephemeral authentication tokens can be obtained by calling `AuthTokenService.CreateToken` and then used with `GenerativeService.BidiGenerateContentConstrained`, either by passing the token in an `access_token` query parameter, or in an HTTP `Authorization` header with "`Token `" prefixed to it.

— https://aistudio.google.com/api-reference/live

**Repo resolution note (our-own fact, not a quote):** the existing text-lane
`"google"` provider block (`config/models.json5:581`) expands
`GOOGLE_API_KEY` against base `https://generativelanguage.googleapis.com/v1beta`
— the SAME host (`generativelanguage.googleapis.com`) as the WSS endpoint
above, so the same key authorizes the Live dial (see Q-V6). No new env var.

**Version pinning:** the endpoint path pins `v1beta`
("The URL is for version `v1beta`." —
https://aistudio.google.com/api-reference/live/bidi-generate-content).
Region pinning: the Gemini Developer API docs above describe no
region-selector on this WSS URL; no region parameter exists in the fetched
official docs.

## 2. Setup turn

The setup message (verbatim):

> `BidiGenerateContentSetup` — Message to be sent in the first (and only in the first) `BidiGenerateContentClientMessage`. Contains configuration that will apply for the duration of the streaming RPC.
>
> Clients should wait for a `BidiGenerateContentSetupComplete` message before sending any additional messages.

Field table (verbatim rows relevant to this repo):

> | `model` | `string` | Required. The model's resource name. This serves as an ID for the Model to use. Format: `models/{model}` |
> | `generationConfig` | `GenerationConfig` | Optional. Generation config. The following fields are not supported: `responseLogprobs` `responseMimeType` `logprobs` `responseSchema` `responseJsonSchema` `stopSequence` `skipResponseCache` `routingConfig` `audioTimestamp` |
> | `systemInstruction` | `Content` | Optional. The user provided system instructions for the model. Note: Only text should be used in parts and content in each part will be in a separate paragraph. |
> | `tools[]` | `Tool` | Optional. A list of `Tools` the model may use to generate the next response. |
> | `realtimeInputConfig` | `RealtimeInputConfig` | Optional. Configures the handling of realtime input. |
> | `sessionResumption` | `SessionResumptionConfig` | Optional. Configures session resumption mechanism. If included, the server will send `SessionResumptionUpdate` messages. |
> | `contextWindowCompression` | `ContextWindowCompressionConfig` | Optional. Configures a context window compression mechanism. If included, the server will automatically reduce the size of the context when it exceeds the configured length. |
> | `inputAudioTranscription` | `AudioTranscriptionConfig` | Optional. If set, enables transcription of voice input. The transcription aligns with the input audio language, if configured. |
> | `outputAudioTranscription` | `AudioTranscriptionConfig` | Optional. If set, enables transcription of the model's audio output. The transcription aligns with the language code specified for the output audio, if configured. |

— https://aistudio.google.com/api-reference/live

Setup example exactly as the official get-started page sends it (verbatim):

```python
setup_message = {
    "setup": {
        "model": f"models/{MODEL_NAME}",
        "responseModalities": ["AUDIO"],
        "systemInstruction": {
            "parts": [{"text": "You are a helpful assistant."}]
        }
    }
}
```

— https://aistudio.google.com/docs/live-api/get-started-websocket
(the page sets `MODEL_NAME = "gemini-3.8-live"`)

Client message envelope — the four legal top-level keys (verbatim):

> ```
> {
>   "setup": BidiGenerateContentSetup,
>   "clientContent": BidiGenerateContentClientContent,
>   "realtimeInput": BidiGenerateContentRealtimeInput,
>   "toolResponse": BidiGenerateContentToolResponse
> }
> ```

— https://aistudio.google.com/api-reference/live/bidi-generate-content

Setup-complete signal (verbatim):

> | `setupComplete` | `BidiGenerateContentSetupComplete` | Output only. Sent in response to a `BidiGenerateContentSetup` message from the client when setup is complete. |

— https://aistudio.google.com/api-reference/live (`BidiGenerateContentServerMessage` messageType union)

Voice selection — the voice field lives in the session config's
`speechConfig` (official capabilities guide, verbatim; note the page prints
SDK snake_case keys):

> To specify a voice, set the voice name within the `speechConfig` object as part of the session configuration:
>
> ```
> config = {
>     "response_modalities": ["AUDIO"],
>     "speech_config": {
>         "voice_config": {"prebuilt_voice_config": {"voice_name": "Kore"}}
>     },
> }
> ```

— https://aistudio.google.com/docs/live-api/capabilities
(wire JSON casing per the API-reference `generationConfig` table, which
lists `speechConfig` as an `object` field:
https://ai.google.dev/api/live — i.e. `speechConfig.voiceConfig.prebuiltVoiceConfig.voiceName`).

Voice id list + default (verbatim):

> The Live API supports 30 different synthisized HD voices, each with distinct characteristics.
>
> If you don't specify a response voice, the default is `Puck`.

— https://firebase.google.com/docs/ai-logic/live-api/limits-and-specs

The 30 voice names (verbatim from the same page's table): `Achernar`,
`Achird`, `Algenib`, `Algieba`, `Alnilam`, `Aoede`, `Autonoe`, `Callirrhoe`,
`Charon`, `Despina`, `Enceladus`, `Erinome`, `Fenrir`, `Gacrux`, `Iapetus`,
`Kore`, `Laomedeia`, `Leda`, `Orus`, `Puck`, `Pulcherrima`, `Rasalgethi`,
`Sadachbia`, `Sadaltager`, `Schedar`, `Sulafat`, `Umbriel`, `Vindemiatrix`,
`Zephyr`, `Zubenelgenubi`.

Also in setup — native-audio models are AUDIO-only (verbatim):

> The native audio models only support `AUDIO response modality. If you need the model response as text, use the output audio transcription feature.

— https://aistudio.google.com/docs/live-api/capabilities

## 3. Audio in (realtime_input)

Technical specification row (verbatim):

> | Input modalities | Audio (raw 16-bit PCM audio, 16kHz, little-endian), images (JPEG <= 1FPS), text |

— https://ai.google.dev/gemini-api/docs/live

Firebase mirror (verbatim):

> - Input audio format: Raw 16 bit PCM audio at 16kHz little-endian
> - Output audio format: Raw 16 bit PCM audio at 24kHz little-endian
>
> To convey the sample rate of input audio, set the MIME type of each audio-containing Blob to a value like `audio/pcm;rate=16000`.

— https://firebase.google.com/docs/ai-logic/live-api/limits-and-specs

Send-audio message shape (verbatim, official raw-WebSocket guide):

```python
audio_message = {
    "realtimeInput": {
        "audio": {
            "data": encoded_data,
            "mimeType": "audio/pcm;rate=16000"
        }
    }
}
```

— https://aistudio.google.com/docs/live-api/get-started-websocket
(`encoded_data` = `base64.b64encode(chunk_bytes).decode('utf-8')` per the same page)

Resampling tolerance (verbatim):

> Audio data in the Multimodal Live API is always raw, little-endian, 16-bit PCM. Audio output always uses a sample rate of 24kHz. Input audio is natively 16kHz, but the Multimodal Live API will resample if needed so any sample rate can be sent. To convey the sample rate of input audio, set the MIME type of each audio-containing Blob to a value like `audio/pcm;rate=16000`.

— https://aistudio.google.com/docs/live-api/capabilities

Chunking guidance (verbatim):

> - Chunk Size and Latency: Send audio in chunks of 20ms to 40ms.

> Don't buffer input audio significantly (such as 1 second) before sending. Send small chunks (20ms - 100ms) to minimize latency.

> Ensure your client application resamples microphone input (often 44.1kHz or 48kHz) to 16kHz before transmission.

— https://aistudio.google.com/docs/live-api/best-practices

**C-O6 confirmation:** the child's native mic framing (L16 s16le mono,
16 kHz, 640-byte / 20 ms chunks) matches the documented input format
exactly ("raw 16-bit PCM audio, 16kHz, little-endian") and sits inside the
recommended 20–40 ms chunk window. `SendAudio` needs NO input resampler hop
for Gemini. The `mediaResolution` field exists only for visual input:
"Optional. The media resolution to use." —
https://aistudio.google.com/api-reference/live
(`BidiGenerateContentRealtimeInput.mediaResolution`); audio is rate-fixed:
"audio streams are tokenized at a fixed rate per second across all
resolution settings" — https://aistudio.google.com/docs/live-api/capabilities.

## 4. Audio out

Technical specification row (verbatim):

> | Output modalities | Audio (raw 16-bit PCM audio, 24kHz, little-endian) |

— https://ai.google.dev/gemini-api/docs/live

Where output audio appears (verbatim field table):

> | `modelTurn` | `Content` | Output only. The content that the model has generated as part of the current conversation with the user. |

— https://aistudio.google.com/api-reference/live (`BidiGenerateContentServerContent`)

Receive path (verbatim code, official capabilities guide):

> ```
> async for response in session.receive():
>     if response.server_content and response.server_content.model_turn:
>         for part in response.server_content.model_turn.parts:
>             if part.inline_data:
>                 audio_data = part.inline_data.data
>                 # Process or play the audio data
> ```

— https://aistudio.google.com/docs/live-api/capabilities

Wire example showing the output MIME type (verbatim, official thinking guide):

```json
{
  "serverContent": {
    "modelTurn": {
      "parts": [
        {
          "inlineData": {
            "mimeType": "audio/pcm;rate=24000",
            "data": "..."
          }
        }
      ]
    },
    "turnComplete": true,
    "interactionStatus": "IN_PROGRESS"
  }
}
```

— https://aistudio.google.com/docs/live-api/thinking

**CONFIRMED: output is 24 kHz** (three independent official pages). Note
the SDK sample writes WAV at that rate: `wf.setframerate(24000) # Output is 24kHz`
— https://aistudio.google.com/docs/live-api/tools. C-O1
`EventAudioChunk.Audio` carries s16le @ `NegotiatedOutputRate()=24000`;
the child resamples to its 16 kHz splice via the existing `Resampler` seam.

## 5. Server VAD config surface

Config tree — `RealtimeInputConfig` (verbatim):

> | Field | Type | Description |
> | `automaticActivityDetection` | `AutomaticActivityDetection` | Optional. If not set, automatic activity detection is enabled by default. If automatic voice detection is disabled, the client must send activity signals. |
> | `activityHandling` | `ActivityHandling` | Optional. Defines what effect activity has. |
> | `turnCoverage` | `TurnCoverage` | Optional. Defines which input is included in the user's turn. |
> | `interimTranscriptTimestampEnabled` | `bool` | Optional. Configures interim transcript timestamps. |

— https://aistudio.google.com/api-reference/live

`AutomaticActivityDetection` (verbatim — these are the ACTUAL knob names;
there is NO `speechStartTimeoutMs` field and NO `initialSensitivity` field
anywhere in the official reference — both brief guesses are absent):

> | `disabled` | `bool` | Optional. If enabled (the default), detected voice and text input count as activity. If disabled, the client must send activity signals. |
> | `startOfSpeechSensitivity` | `StartSensitivity` | Optional. Determines how likely speech is to be detected. |
> | `prefixPaddingMs` | `int32` | Optional. The required duration of detected speech before start-of-speech is committed. The lower this value, the more sensitive the start-of-speech detection is and shorter speech can be recognized. However, this also increases the probability of false positives. |
> | `endOfSpeechSensitivity` | `EndSensitivity` | Optional. Determines how likely detected speech is ended. |
> | `silenceDurationMs` | `int32` | Optional. The required duration of detected non-speech (e.g. silence) before end-of-speech is committed. The larger this value, the longer speech gaps can be without interrupting the user's activity but this will increase the model's latency. |

— https://aistudio.google.com/api-reference/live

Sensitivity enums (verbatim):

> | `START_SENSITIVITY_UNSPECIFIED` | The default is START_SENSITIVITY_HIGH. |
> | `START_SENSITIVITY_HIGH` | Automatic detection will detect the start of speech more often. |
> | `START_SENSITIVITY_LOW` | Automatic detection will detect the start of speech less often. |

> | `END_SENSITIVITY_UNSPECIFIED` | The default is END_SENSITIVITY_HIGH. |
> | `END_SENSITIVITY_HIGH` | Automatic detection ends speech more often. |
> | `END_SENSITIVITY_LOW` | Automatic detection ends speech less often. |

— https://aistudio.google.com/api-reference/live

`ActivityHandling` (verbatim):

> | `ACTIVITY_HANDLING_UNSPECIFIED` | If unspecified, the default behavior is `START_OF_ACTIVITY_INTERRUPTS`. |
> | `START_OF_ACTIVITY_INTERRUPTS` | If true, start of activity will interrupt the model's response (also called "barge in"). The model's current response will be cut-off in the moment of the interruption. This is the default behavior. |
> | `NO_INTERRUPTION` | The model's response will not be interrupted. |

— https://aistudio.google.com/api-reference/live

Configuration example (verbatim, SDK casing):

> ```
> config = {
>     "response_modalities": ["AUDIO"],
>     "realtime_input_config": {
>         "automatic_activity_detection": {
>             "disabled": False, # default
>             "start_of_speech_sensitivity": types.StartSensitivity.START_SENSITIVITY_LOW,
>             "end_of_speech_sensitivity": types.EndSensitivity.END_SENSITIVITY_LOW,
>             "prefix_padding_ms": 20,
>             "silence_duration_ms": 100,
>         }
>     }
> }
> ```

— https://aistudio.google.com/docs/live-api/capabilities

Default numeric values (verbatim — the ONLY default number the docs
publish for these knobs):

> - `prefixPaddingMs`: The amount of audio to include before speech is detected. This "look-back" ensures the model captures the full onset of speech, including the first syllable which may start before the VAD triggers. A value of `0` may cause the beginning of words to be clipped.
> - `silenceDurationMs`: How long the server waits through silence before ending a speech turn. This determines how tolerant the system is of natural mid-sentence pauses (e.g., thinking, breathing, or clause boundaries).
>
> - Recommended (500ms–800ms): Provides a good balance—the model receives complete, contextually rich audio chunks while keeping latency reasonable. The server's internal default is approximately 800ms.

— https://aistudio.google.com/docs/live-api/capabilities

Manual (push-to-talk) mode (verbatim):

> the automatic VAD can be disabled by setting `realtimeInputConfig.automaticActivityDetection.disabled` to `true` in the setup message. In this configuration the client is responsible for detecting user speech and sending `activityStart` and `activityEnd` messages at the appropriate times.

— https://aistudio.google.com/docs/live-api/capabilities

Audio-stream pause signal (verbatim):

> When the audio stream is paused for more than a second (for example, because the user switched off the microphone), an `audioStreamEnd` event should be sent to flush any cached audio. The client can resume sending audio data at any time.

— https://aistudio.google.com/docs/live-api/capabilities

`TurnCoverage` defaults (verbatim — note the model-dependent default):

> | `TURN_COVERAGE_UNSPECIFIED` | If unspecified, a default behavior is selected based on the model. E.g., for Gemini 2.5, the default is `TURN_INCLUDES_ONLY_ACTIVITY`, while for Gemini 3.1 and onwards, it's `TURN_INCLUDES_AUDIO_ACTIVITY_AND_ALL_VIDEO`. |
> | `TURN_INCLUDES_ONLY_ACTIVITY` | Includes activity since the last turn, excluding inactivity (e.g. silence on the audio stream). |
> | `TURN_INCLUDES_ALL_INPUT` | Includes all realtime input since the last turn, including inactivity (e.g. silence on the audio stream). |

— https://aistudio.google.com/api-reference/live
(and for the pinned model: "Turn coverage: Defaults to
`TURN_INCLUDES_AUDIO_ACTIVITY_AND_ALL_VIDEO`." —
https://aistudio.google.com/docs/models/gemini-3.8-live)

Server-side VAD signal surface (verbatim):

> | `voiceActivity` | `VoiceActivity` | Output only. Voice activity detected in audio stream. |

> | `type` | `Type` | Output only. The type of the VAD(voice activity detection) signal. |
> | `audioOffset` | `Duration` | Output only. The time voice activity detected in audio time, relative to the start of the audio stream. |

> | `ACTIVITY_START` | Start of sentence signal. |
> | `ACTIVITY_END` | End of sentence signal. |

— https://aistudio.google.com/api-reference/live

### C-O1 event mapping (VAD side)

| C-O1 event | Gemini wire field (quoted above) |
|---|---|
| `EventTurnStart` | `voiceActivity.type: ACTIVITY_START` and/or `ActivityStart`-committed speech (server VAD start-of-speech) |
| `EventInterimTranscript` | `serverContent.interimInputTranscription` |
| `EventTurnFinal` | `serverContent.inputTranscription` (final) with `serverContent.turnComplete` closing the USER turn; model-side `turnComplete` closes the MODEL turn |
| `EventInterrupted` | `serverContent.interrupted: true` |
| `EventGoAway` | `goAway` server message (`timeLeft`) |
| `EventToolCallCancelled` | `toolCallCancellation` (`ids[]`) |

## 6. Interruption semantics

Barge-in detection server-side (verbatim):

> | `interrupted` | `bool` | Output only. If true, indicates that a client message has interrupted current model generation. If the client is playing out the content in real time, this is a good signal to stop and empty the current playback queue. |

— https://aistudio.google.com/api-reference/live

Client obligation on interrupt (verbatim):

> - Interruption Handling: When the user speaks while the model is replying, the server sends a `server_content` message with `"interrupted": true`. You must immediately discard your client-side audio buffer to prevent the agent from continuing to talk over the user.

— https://aistudio.google.com/docs/live-api/best-practices

VAD-cancel semantics (verbatim):

> When VAD detects an interruption, the ongoing generation is canceled and discarded. Only the information already sent to the client is retained in the session history. The server then sends a `BidiGenerateContentServerContent` message to report the interruption.
>
> The Gemini server then discards any pending function calls and sends a `BidiGenerateContentServerContent` message with the IDs of the canceled calls.

— https://aistudio.google.com/docs/live-api/capabilities

`toolCallCancellation` shape (verbatim):

> Notification for the client that a previously issued `ToolCallMessage` with the specified `id` s should not have been executed and should be cancelled. If there were side-effects to those tool calls, clients may attempt to undo the tool calls. This message occurs only in cases where the clients interrupt server turns.

> | `ids[]` | `string` | Output only. The ids of the tool calls to be cancelled. |

— https://aistudio.google.com/api-reference/live

Interrupted-turn message ordering (verbatim):

> | `generationComplete` | `bool` | Output only. If true, indicates that the model is done generating. When model is interrupted while generating there will be no 'generation_complete' message in interrupted turn, it will go through 'interrupted > turn_complete'. When model assumes realtime playback there will be delay between generation_complete and turn_complete that is caused by model waiting for playback to finish. |

— https://aistudio.google.com/api-reference/live

**Explicit client interrupt message:** there is NO dedicated
`interrupt` client message in the documented four-key client envelope
(§2). The documented implicit mechanisms are: (a) user speech with default
`ACTIVITY_HANDLING_UNSPECIFIED` ⇒ "`START_OF_ACTIVITY_INTERRUPTS` … will
interrupt the model's response" (https://aistudio.google.com/api-reference/live);
(b) an explicit `clientContent` send — "For conversational Live models, a
message here interrupts any current model generation."
(https://aistudio.google.com/api-reference/live). C-O1 `Interrupt()` maps
to (b): send an empty `clientContent` (`turns: []`, `turnComplete: false`
to avoid triggering generation) and gate playback on the resulting
`interrupted: true`.

## 7. Transcription events

Enablement (verbatim):

> To enable transcription of the model's audio output, send `output_audio_transcription` in the setup config. The transcription language is inferred from the model's response.

> To enable transcription of the model's audio input, send `input_audio_transcription` in setup config.

— https://aistudio.google.com/docs/live-api/capabilities
(wire keys per the setup field table: `inputAudioTranscription` /
`outputAudioTranscription`, §2)

Where deltas land (verbatim field table, `BidiGenerateContentServerContent`):

> | `inputTranscription` | `BidiGenerateContentTranscription` | Output only. Input audio transcription. The transcription is sent independently of the other server messages and there is no guaranteed ordering. |
> | `interimInputTranscription` | `BidiGenerateContentTranscription` | Output only. Low latency transcription updated while the user is speaking. This field is subject to frequent updates. |
> | `outputTranscription` | `BidiGenerateContentTranscription` | Output only. Output audio transcription. These transcriptions are part of the Generation output of the server. The last output transcription of this turn is sent before either `generationComplete` or `interrupted`, which in turn are followed by `turnComplete`. There is no guaranteed exact ordering between transcriptions and other `modelTurn` output but the server tries to send the transcripts close to the corresponding audio output. |

— https://aistudio.google.com/api-reference/live

`BidiGenerateContentTranscription` shape (verbatim):

> | `text` | `string` | Transcription text. |
> | `languageCode` | `string` | The BCP-47 language code of the transcription. |
> | `startOffset` | `Duration` | Optional. Start offset in time of the transcription relative to the start of the audio. |
> | `endOffset` | `Duration` | Optional. End offset in time of the transcription relative to the start of the audio. |

— https://aistudio.google.com/api-reference/live

Final vs partial semantics: the docs define exactly two user-side
carriers — `interimInputTranscription` ("Low latency transcription updated
while the user is speaking") = C-O1 `EventInterimTranscript(Final=false)`;
`inputTranscription` = the committed transcription
(C-O1 `EventTurnFinal` text). Assistant side: `outputTranscription`
segments; the ordering guarantee "The last output transcription of this
turn is sent before either `generationComplete` or `interrupted`"
supports C-O9's rule (commit the assistant row on the final segment;
an interrupted generation commits its partial before `interrupted`).
Transcription surcharge (verbatim):

> - Transcription surcharge: When audio-to-text transcription is enabled (`inputAudioTranscription` or `outputAudioTranscription`), the API charges for all text tokens generated for transcription at the text token output rate in addition to the standard audio token costs.

— https://aistudio.google.com/docs/live-api/best-practices

`AudioTranscriptionConfig` also supports (verbatim):

> | `languageCodes[]` | `string` | Optional. BCP-47 language codes providing hints about the languages present in the audio. |
> | `customVocabulary[]` | `string` | Optional. A list of custom vocabulary phrases to bias the speech recognition model toward recognizing specific terms (product names, proper nouns, jargon). |
> | `mode` | `Mode` | Optional. Configures transcription mode. Supported values: `VERBATIM`, `SMART`. If unspecified, defaults to `VERBATIM` transcription. |

— https://aistudio.google.com/api-reference/live
(NOTE: this `VERBATIM` is an INPUT-TRANSCRIPTION mode — it governs how the
user's speech is transcribed, NOT how the model speaks. It is not a
verbatim TTS mechanism; see Q-V1.)

## 8. Function declarations & tool round-trip

Declare in setup (verbatim): `tools[]` → `Tool` (§2 field table). Official
example (verbatim):

```python
turn_on_the_lights = {"name": "turn_on_the_lights"}
turn_off_the_lights = {"name": "turn_off_the_lights"}

tools = [{"function_declarations": [turn_on_the_lights, turn_off_the_lights]}]
config = {"response_modalities": ["AUDIO"], "tools": tools}
```

— https://aistudio.google.com/docs/live-api/tools

Receive `toolCall` (verbatim field tables):

> | `toolCall` | `BidiGenerateContentToolCall` | Output only. Request for the client to execute the `functionCalls` and return the responses with the matching `id` s. |

> | `functionCalls[]` | `FunctionCall` | Output only. The function call to be executed. |

> | `toolCallCancellation` | `BidiGenerateContentToolCallCancellation` | Output only. Notification for the client that a previously issued `ToolCallMessage` with the specified `id` s should be cancelled. |

— https://aistudio.google.com/api-reference/live

Send `toolResponse` (verbatim):

> | `toolResponse` | `BidiGenerateContentToolResponse` | Client generated response to a `ToolCall` received from the server. Individual `FunctionResponse` objects are matched to the respective `FunctionCall` objects by the `id` field. |

> | `functionResponses[]` | `FunctionResponse` | Optional. The response to the function calls. |

— https://aistudio.google.com/api-reference/live

Raw-WebSocket round-trip example (verbatim):

```python
tool_response_message = {
    "toolResponse": {
        "functionResponses": function_responses
    }
}
```

with each entry shaped:

```python
function_responses.append({
    "name": fc["name"],
    "id": fc["id"],
    "response": response_data
})
```

— https://aistudio.google.com/docs/live-api/get-started-websocket

Manual handling requirement (verbatim):

> Unlike the `generateContent` API, the Live API doesn't support automatic tool response handling. You must handle tool responses manually in your client code.

— https://aistudio.google.com/docs/live-api/tools

Blocking vs non-blocking (verbatim):

> Function calling executes sequentially by default, meaning execution pauses until the results of each function call are available.

> Asynchronous function calling is supported on `gemini-3.8-live` and required on `gemini-3.8-live-extended-thinking`. It is not supported on `gemini-3.1-flash-live-preview`; for that model, execution pauses until you send the tool response.

> turn_on_the_lights = {"name": "turn_on_the_lights", "behavior": "NON_BLOCKING"} # turn_on_the_lights will run asynchronously

Scheduling of async responses (verbatim):

> - Interrupt what it's doing and tell you about the response it got right away (`scheduling="INTERRUPT"`),
> - Wait until it's finished with what it's currently doing (`scheduling="WHEN_IDLE"`),
> - Or do nothing and use that knowledge later on in the discussion (`scheduling="SILENT"`)

— https://aistudio.google.com/docs/live-api/tools
(`scheduling` rides INSIDE the `FunctionResponse.response` object per the
same page's example.)

C-O7 vendor-native tool route maps to: `toolCall.functionCalls[]` →
C-O1 `EventToolCall(ID, Name, Args)`; `toolResponse.functionResponses[]`
matched by `id`; `toolCallCancellation.ids[]` → `EventToolCallCancelled`.

## 9. Context/history (clientContent)

`BidiGenerateContentClientContent` (verbatim):

> Incremental update of the current conversation delivered from the client. All of the content here is unconditionally appended to the conversation history and used as part of the prompt to the model to generate content.
>
> For conversational Live models, a message here interrupts any current model generation. For TTS models, `turn_complete = false` queues text, style, and speed without interrupting active audio generation, and `turn_complete = true` flushes the turn.

> | `turns[]` | `Content` | Optional. The content appended to the current conversation with the model. For single-turn queries, this is a single instance. For multi-turn queries, this is a repeated field that contains conversation history and the latest request. |
> | `turnComplete` | `bool` | Optional. If true, indicates that the server content generation should start with the currently accumulated prompt. Otherwise, the server awaits additional messages before starting generation. |

— https://aistudio.google.com/api-reference/live

Mid-session append support (verbatim):

> For Gemini 3.8 and 3.1 models, if you want to seed initial conversation history using `send_client_content` before starting a realtime stream, set `initial_history_in_client_content` to `true` in your session config's `history_config`. You can also use `send_client_content` mid-session to append structured text turns.

> | `send_client_content` is supported throughout the entire session lifecycle with explicit roles (`user` or `model`). `turn_complete=true` unconditionally interrupts generation. |

— https://aistudio.google.com/docs/live-api/capabilities

Turn example (verbatim):

```python
turns = [
    {"role": "user", "parts": [{"text": "What is the capital of France?"}]},
    {"role": "model", "parts": [{"text": "Paris"}]},
]

await session.send_client_content(turns=turns, turn_complete=False)

turns = [{"role": "user", "parts": [{"text": "What is the capital of Germany?"}]}]
await session.send_client_content(turns=turns, turn_complete=True)
```

— https://aistudio.google.com/docs/live-api/capabilities

Initial-history config (verbatim):

> | `initialHistoryInClientContent` | `bool` | Optional. If true, after sending `setupComplete`, the server will wait and at first process `clientContent` messages until `turnComplete` is `true`. This initial history will not trigger a model call and may end with role `MODEL`. After `turnComplete` is `true`, the client can start the realtime conversation via `realtimeInput`. |

— https://aistudio.google.com/api-reference/live

**systemInstruction mid-session update: NOT supported.** (verbatim):

> The initial message sent after establishing the WebSocket connection sets the session configuration, which includes the model, generation parameters, system instructions, and tools.
>
> You cannot update the configuration while the connection is open. However, you can change the configuration parameters, except the model, when pausing and resuming via the session resumption mechanism.

— https://ai.google.dev/api/live

C-O1 `AppendTurn(role, text, interrupt)` maps to `clientContent` with
`turns: [{role, parts:[{text}]}]`; `turnComplete=true` when the caller
wants generation triggered (and per the docs, `turnComplete=true` also
"unconditionally interrupts generation" — the C-O1 `interrupt` flag's
documented equivalent).

## 10. Session lifecycle

BASELINE RE-VERIFIED 2026-11-29 (all quotes verbatim):

> - Session context window is limited to 128k tokens.
>
> Due to this context window limit, here are the approximate maximum session lengths based on input modalities:
>
> - Audio-only input sessions are limited to 15 minutes.
> - Video + audio input are limited to 2 minutes.
> - Connection length is limited to about 10 minutes.
>
> You'll receive a going away notification about 60 seconds before the connection ends.
>
> Here are some options for handling session-related limits:
>
> - Compress the session context window so that the server automatically maintains the context size within the limit.
> - Resume a session to prevent losing conversation context during brief network disconnects or after receiving a going away notification.

— https://firebase.google.com/docs/ai-logic/live-api/limits-and-specs

Context window by model tier (verbatim):

> A session has a context window limit of:
>
> - 128k tokens for native audio output models
> - 32k tokens for other Multimodal Live API models

— https://aistudio.google.com/docs/live-api/capabilities

Audio token rate (verbatim):

> Use `ContextWindowCompressionConfig` for long sessions, as native audio tokens accumulate rapidly (approximately 25 tokens per sec of audio).

— https://aistudio.google.com/docs/live-api/best-practices

`goAway` message + field (verbatim):

> | `goAway` | `GoAway` | Output only. A notice that the server will soon disconnect. |

> | `timeLeft` | `Duration` | The remaining time before the connection will be terminated as ABORTED. This duration will never be less than a model-specific minimum, which will be specified together with the rate limits for the model. |

> The server sends a GoAway message that signals that the current connection will soon be terminated. This message includes the timeLeft, indicating the remaining time and lets you take further action before the connection will be terminated as ABORTED.

— https://aistudio.google.com/api-reference/live ;
https://aistudio.google.com/docs/live-api/session-management

`generationComplete` usage (verbatim):

> - Handle generationComplete signals: Use the `generationComplete` message to know when the model has finished generating a response, so your application can update its UI or proceed with the next action.

— https://aistudio.google.com/docs/live-api/best-practices

### Compression config keys

Setup field (verbatim): `contextWindowCompression` →
`ContextWindowCompressionConfig` (§2). Shape (verbatim):

> Union field `compressionMechanism`. The context window compression mechanism used. `compressionMechanism` can be only one of the following:
>
> | `slidingWindow` | `SlidingWindow` | A sliding-window mechanism. |
> | `triggerTokens` | `int64` | The number of tokens (before running a turn) required to trigger a context window compression. This can be used to balance quality against latency as shorter context windows may result in faster model responses. However, any compression operation will cause a temporary latency increase, so they should not be triggered frequently. If not set, the default is 80% of the model's context window limit. This leaves 20% for the next user request/model response. |

> The SlidingWindow method operates by discarding content at the beginning of the context window. The resulting context will always begin at the start of a USER role turn. System instructions and any `BidiGenerateContentSetup.prefixTurns` will always remain at the beginning of the result.
>
> | `targetTokens` | `int64` | The target number of tokens to keep. The default value is trigger_tokens/2. Discarding parts of the context window causes a temporary latency increase so this value should be calibrated to avoid frequent compression operations. |

— https://aistudio.google.com/api-reference/live

**A4 compression number CONFIRMED: trigger default = 80% of the context
window limit** ("If not set, the default is 80% of the model's context
window limit"), with documented side effects: recall loss
("Context compression will cause conversation history loss." —
https://docs.cloud.google.com/gemini-enterprise-agent-platform/models/live-api/best-practices)
and a latency spike ("any compression operation will cause a temporary
latency increase" — api-reference, above). Tuning bounds published by the
Gemini Enterprise Agent Platform page (verbatim): trigger_tokens min 5,000
max 128,000; target_tokens min 0 max 128,000
(https://docs.cloud.google.com/gemini-enterprise-agent-platform/models/live-api/start-manage-session).

### Session resumption

Setup field (verbatim): `sessionResumption` → `SessionResumptionConfig` (§2).
Shapes (verbatim):

> | `handle` | `string` | The handle of a previous session. If not present then a new session is created. Session handles come from `SessionResumptionUpdate.token` values in previous connections. |

> Only sent if `BidiGenerateContentSetup.sessionResumption` was set.
>
> | `newHandle` | `string` | New handle that represents a state that can be resumed. Empty if `resumable`=false. |
> | `resumable` | `bool` | True if the current session can be resumed at this point. Resumption is not possible at some points in the session. For example, when the model is executing function calls or generating. Resuming the session (using a previous session token) in such a state will result in some data loss. In these cases, `newHandle` will be empty and `resumable` will be false. |

— https://aistudio.google.com/api-reference/live

Token validity (verbatim):

> Resumption tokens are valid for 2 hr after the last sessions termination.

— https://aistudio.google.com/docs/live-api/session-management

Best-practices retention rule (verbatim):

> - Implement session resumption: The server may periodically reset the WebSocket connection. Use session resumption to seamlessly reconnect without losing context. Retain the latest resumption token from `SessionResumptionUpdate` messages and pass it as the handle when reconnecting. Resumption tokens are valid for 2 hours after the last session terminates.

— https://aistudio.google.com/docs/live-api/best-practices

Post-drop state retention — **the ~10-minute number** (verbatim, note the
source is the Google Cloud Agent Platform doc, and it hedges "typically"):

> The resumption window is finite (typically around 10 minutes). If the client does not reconnect within this timeframe, the session state is discarded to free up server resources.

— https://docs.cloud.google.com/gemini-enterprise-agent-platform/models/live-api/start-manage-session

Transparent mode (verbatim, same page):

> When transparent mode is enabled, the index of the client message that corresponds with the context snapshot is explicitly returned. This helps identify which client message you need to send again, when you resume the session from the resumption handle.

(see §Discovered issues #4 — the aistudio api-reference does NOT document
transparent mode or `last_consumed_client_message_index`.)

**A4 baseline verdict: CONFIRMED with two hedges** — (a) the "~10 min
resume-state" number is published only on the Agent Platform page with
"typically" hedging and is absent from aistudio/firebase; (b) the same
Agent Platform page also says "You can resume a previous session within 24
hours", which contradicts aistudio's 2-hour validity — see §Discovered
issues #1. The conservative pin for C-O8 remains: retain only the LATEST
handle, treat 2 h (aistudio) as the validity bound, assume ≤10 min
server-side state.

C-O8 adapter mapping: `goAway.timeLeft` → `EventGoAway(ReconnectBy)`; new
dial with `sessionResumption: {handle: <latest newHandle>}`; fresh-session
fallback seeded via `clientContent` history replay
(`initialHistoryInClientContent` or plain `turns[]` append).

## 11. Rate limits + cost

Live-specific published limits (verbatim, Firebase mirror):

> The Live API has rate limits for both concurrent sessions per Firebase project as well as tokens per minute (TPM).
>
> - Gemini Developer API:
>   - Limits vary based on your project's Gemini Developer API "usage tier" (see their rate limits documentation)
> - Agent Platform Gemini API (formerly Vertex AI):
>   - 1,000 concurrent sessions per Firebase project
>   - 4M tokens per minute

— https://firebase.google.com/docs/ai-logic/live-api/limits-and-specs

The fetched Gemini Developer API rate-limits page
(https://ai.google.dev/gemini-api/docs/rate-limits) does NOT publish a
per-model RPM/RPD table for the Live models (it covers other models and
tier mechanics; "Rate limits depend on a variety of factors (such as your
usage tier) and can be viewed in Google AI Studio"). No Live RPM number is
quotable from official docs as of retrieval date — record as NOT-PUBLISHED.

Models supporting Live today (verbatim):

> | Model | Description | Endpoint |
> | Gemini 3.8 Live | The default option for most low-latency voice agent experiences and real-time dialogue without reasoning delays. | `gemini-3.8-live` |
> | Gemini 3.8 Live Extended Thinking | Our high-reasoning audio-to-audio model, recommended when higher background reasoning is required during live interactions. | `gemini-3.8-live-extended-thinking` |
> | Gemini 3.1 Flash Live | Legacy audio-to-audio preview model. We recommend updating to Gemini 3.8 Live. | `gemini-3.1-flash-live-preview` |
> | Gemini 2.5 Flash Live | Our flagship Live API model for low-latency, bidirectional voice and video agents with native audio reasoning. | `gemini-2.5-flash-native-audio-preview-12-2025` |

— https://aistudio.google.com/docs/models

Model facts for the pinned default (verbatim):

> Gemini 3.8 Live (`gemini-3.8-live`) is the default option for low-latency, audio-to-audio voice agent experiences and real-time dialogue without reasoning delays.
>
> | Model code | `gemini-3.8-live` |
> | Input token limit | 131,072 |
> | Output token limit | 65,536 |
> | Function calling | Supported |
> | Live API | Supported |

— https://aistudio.google.com/docs/models/gemini-3.8-live

Pricing, Live tier (verbatim):

> Gemini 3.8 Live, Gemini 3.8 Live Extended Thinking, and Gemini 3.1 Flash Live Preview
>
> `gemini-3.8-live`, `gemini-3.8-live-extended-thinking`, `gemini-3.1-flash-live-preview`
>
> | Input price | Free of charge | $0.75 (text) $3.00 or $0.005/min (audio) $1.00 or $0.002/min (image/video) |
> | Output price (including thinking tokens) | Free of charge | $4.50 (text) $12.00 or $0.018/min (audio) |

— https://aistudio.google.com/docs/pricing

Billing model warning (verbatim):

> The API charges you per turn for all tokens present in the session context window. … Re-billing: Past tokens are re-processed and accounted for in each new turn, up to your configured context window size. As a session lengthens, the cost per turn increases because the conversational history is re-processed.

— https://aistudio.google.com/docs/live-api/best-practices

2.5-generation shutdown context (verbatim, banner on the Firebase page):

> Gemini 2.5 models are deprecated or shut down. For the Agent Platform Gemini API, all general-use Gemini 2.5 models have shut down. For the Gemini Developer API, starting December 1, 2026, requests to the general-use Gemini 2.5 Flash and Pro models will be automatically routed to newer models (which may cause breaking changes; learn more).

— https://firebase.google.com/docs/ai-logic/live-api/limits-and-specs

## 12. Decisions

### Q-V1 — Can a function declaration force the model to SPEAK a given string verbatim?

**VERDICT: NO** (no documented mechanism).

The official Live docs contain NO feature that forces the model's spoken
audio to reproduce a given string. Function calling is a data round-trip:
`toolCall` → client executes → `toolResponse` → the MODEL generates its
own audio from the result; nothing in the docs lets the client inject
audio or dictate the model's spoken text. The only "verbatim" in the docs
is a TRANSCRIPTION mode, not speech: "`mode` … Supported values:
`VERBATIM`, `SMART`. If unspecified, defaults to `VERBATIM` transcription."
(https://aistudio.google.com/api-reference/live, `AudioTranscriptionConfig`
— governs how USER speech is transcribed). There is no documented forced
invocation (no `tool_choice`/`forced` analog appears anywhere in the Live
reference). Steering the model via systemInstruction/tool descriptions to
"speak exactly" is best-effort prompt engineering, explicitly NOT a wire
guarantee. **C-O5 resolution: candidate A (forced function call) is not
freezable as a verbatim guarantee; VERBATIM mode = candidate B (hybrid).**

### Q-V2 — Does function calling interrupt the model's natural audio cleanly (no preamble)?

**VERDICT: PARTIAL** (interrupt semantics documented; preamble-free speech
NOT guaranteed anywhere).

What IS documented: blocking tools pause the conversation —
"turn_off_the_lights will still pause all interactions with the model"
(https://aistudio.google.com/docs/live-api/tools); async `scheduling`
controls delivery — "`scheduling="INTERRUPT"` … Interrupt what it's doing
and tell you about the response it got right away"
(same page); barge-in during generation cancels pending calls — "The
Gemini server then discards any pending function calls and sends a
`BidiGenerateContentServerContent` message with the IDs of the canceled
calls" (https://aistudio.google.com/docs/live-api/capabilities). What is
NOT documented: any guarantee that the model produces no preamble speech
("let me check that…") before/around invoking a tool, or that it will
speak a `FunctionResponse` payload word-for-word. The docs even document
the OPPOSITE tendency for one model: "The model streams intermediate
conversational fillers while processing"
(https://aistudio.google.com/docs/live-api/thinking,
`gemini-3.8-live-extended-thinking`). Any preamble-free behavior is an
empirical property to probe in 02/03 against the real service, not a
frozen wire fact.

### Q-V3 — Is the HYBRID (duck hosted output + splice local qwen3-TTS audio) feasible — does the protocol tolerate silence / no continuous speech requirement?

**VERDICT: YES** (protocol requires continuous *input*, tolerates
continuous *silence*; ducking is a client-side playback decision).

Evidence, all verbatim:
- Realtime input never forces generation: "Can be sent continuously
  without interruption to model generation." and "End of turn is not
  explicitly specified, but is rather derived from user activity (for
  example, end of speech)."
  (https://aistudio.google.com/api-reference/live,
  `BidiGenerateContentRealtimeInput`).
- Silence is explicitly NOT activity: "`TURN_INCLUDES_ONLY_ACTIVITY` —
  Includes activity since the last turn, excluding inactivity (e.g.
  silence on the audio stream)."
  (https://aistudio.google.com/api-reference/live).
- Mic-pause handling exists: "an `audioStreamEnd` event should be sent to
  flush any cached audio. The client can resume sending audio data at any
  time." (https://aistudio.google.com/docs/live-api/capabilities).
- There is NO server-side output-mute primitive in the documented message
  set — "ducking" is implemented client-side by simply not enqueueing
  `serverContent.modelTurn` audio while the local TTS splice plays, plus
  honoring `interrupted: true` ("You must immediately discard your
  client-side audio buffer" — best-practices). Keep streaming mic audio
  (silence included) throughout so VAD state and turn boundaries stay
  live; on `gemini-3.8-live`, "Proactive audio | Permanently enabled"
  (capabilities) additionally makes the model "ignore out of context
  speech" — favorable, not required.
- Mechanism for C-O5 (named): VERBATIM = `clientContent`-free local TTS
  render + child-side playback-gate on the hosted lane. No reconnect, no
  protocol violation, mic lane stays open.

### Q-V4 — Can arbitrary assistant/user text turns be appended mid-session (no reconnect)?

**VERDICT: YES.**

> "You can also use `send_client_content` mid-session to append structured text turns." — https://aistudio.google.com/docs/live-api/capabilities

> "`send_client_content` is supported throughout the entire session lifecycle with explicit roles (`user` or `model`)." — same page

> "All of the content here is unconditionally appended to the conversation history and used as part of the prompt to the model to generate content." — https://aistudio.google.com/api-reference/live

PARAPHRASE mode therefore needs no reconnect: append the director reply as
a `clientContent` turn with `role: "model"`… NOTE the interrupt caveat:
"For conversational Live models, a message here interrupts any current
model generation" and "`turn_complete=true` unconditionally interrupts
generation" — so use `turnComplete=false` to queue without interrupting,
`turnComplete=true` to flush and trigger voicing. C-O1 `AppendTurn`'s
`interrupt` flag maps to exactly this bit. `systemInstruction` CANNOT be
updated mid-session ("You cannot update the configuration while the
connection is open." — https://ai.google.dev/api/live).

### Q-V5 — Does hosted VAD emit one final turn per pause?

**VERDICT: YES** (one end-of-speech commit per silence gap — the docs
document exactly this granularity).

> "`silenceDurationMs`: … The required duration of detected non-speech (e.g. silence) before end-of-speech is committed." — https://aistudio.google.com/api-reference/live

> "Too low (e.g., 100ms–200ms): The system ends speech turns during natural pauses, splitting a single utterance into multiple small audio fragments." — https://aistudio.google.com/docs/live-api/capabilities

So hosted VAD ALREADY finalizes per pause (server internal default
silenceDurationMs ≈ 800 ms) and hands the child one final
`inputTranscription` + `turnComplete` per committed speech turn. The
child's turn_confirm aggregation is therefore COMPLEMENTARY, not
redundant: hosted finals can fragment a long utterance at natural pauses
(the doc's own warning), so the child may still merge rapid successive
finals within `turn_confirm_ms`; the leg must treat each hosted final as
an already-VAD-confirmed turn (no extra RMS confirmation), which is the
C-O4 `already-final` clause. Configure `silenceDurationMs` in the
recommended 500–800 ms band ("Recommended (500ms–800ms)").

### Q-V6 — Which model ids support Live today, at what audio-second price, and does the text-lane GOOGLE_API_KEY authorize the Live endpoint?

**VERDICT: YES** (on all three sub-questions).

- Model ids (verbatim): `gemini-3.8-live`, `gemini-3.8-live-extended-thinking`,
  `gemini-3.1-flash-live-preview`, `gemini-2.5-flash-native-audio-preview-12-2025`
  (https://aistudio.google.com/docs/models). PIN: `gemini-3.8-live`
  ("the default option … `Live API` Supported",
  https://aistudio.google.com/docs/models/gemini-3.8-live).
- Audio price (verbatim): input "$3.00 or $0.005/min (audio)", output
  "$12.00 or $0.018/min (audio)" (https://aistudio.google.com/docs/pricing,
  the row covering all three 3.x/2.5 Live ids); audio tokens at "approximately
  25 tokens per sec of audio" (best-practices). Blended ≈ $0.023/min of
  conversation, compounding per the re-billing model (§11).
- Key authorization: the Live endpoint is the SAME host as the text lane —
  "wss://generativelanguage.googleapis.com/ws/…" with "your API key as a
  query parameter" (https://aistudio.google.com/docs/live-api/get-started-websocket);
  the repo's `config/models.json5` "google" provider already resolves
  GOOGLE_API_KEY against `generativelanguage.googleapis.com/v1beta`. Same
  key, same project, same service ⇒ authorized. Caveat (NOT official docs —
  Google AI forum post): "Starting June 19, 2026, the Gemini API will stop
  accepting requests from unrestricted API keys" — the adapter should note
  that keys must be API-restricted, but this is community/forum, not the
  frozen reference.

---

## Pins for C-O

The table master.md needs to amend C-O2 (`omni_model`/`omni_base_url`),
C-O6 (output rate), and the VAD defaults — sufficient WITHOUT re-reading
raw docs:

| Pin | Value | Source (quoted above) |
|---|---|---|
| `omni_vendor` | `gemini` | C-O2 (our-defined) |
| `omni_model` | `gemini-3.8-live` | https://aistudio.google.com/docs/models/gemini-3.8-live |
| `omni_base_url` | `wss://generativelanguage.googleapis.com/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent` (append `?key=${GOOGLE_API_KEY}`) | https://aistudio.google.com/docs/live-api/get-started-websocket |
| Ephemeral variant (optional, production) | `…BidiGenerateContentConstrained?access_token={short-lived-token}` | same page |
| Version pin | `v1beta` in the WSS path | https://aistudio.google.com/api-reference/live/bidi-generate-content |
| Model resource name in setup | `models/gemini-3.8-live` (`Format: models/{model}`) | https://aistudio.google.com/api-reference/live |
| Response modality | `responseModalities: ["AUDIO"]` (AUDIO-only on native audio models) | get-started-websocket; capabilities |
| Output rate (`NegotiatedOutputRate`) | **24000 Hz**, raw 16-bit PCM little-endian, base64 in `serverContent.modelTurn.parts[].inlineData` (`audio/pcm;rate=24000`) | ai.google.dev/gemini-api/docs/live; api-reference; live-api/thinking |
| Input format | 16 kHz, 16-bit, little-endian PCM; MIME `audio/pcm;rate=16000`; chunks 20–40 ms | ai.google.dev/gemini-api/docs/live; best-practices |
| Voice field | `speechConfig.voiceConfig.prebuiltVoiceConfig.voiceName` (SDK: `speech_config.voice_config.prebuilt_voice_config.voice_name`) | capabilities |
| Default voice | `Puck` (30 HD voices available; full list §2) | firebase limits-and-specs |
| VAD knob path | `setup.realtimeInputConfig.automaticActivityDetection.{disabled, startOfSpeechSensitivity, prefixPaddingMs, endOfSpeechSensitivity, silenceDurationMs}` | api-reference |
| VAD defaults | sensitivities default HIGH; `silenceDurationMs` server internal default ≈800 ms (recommended band 500–800); `prefixPaddingMs` no published default; NO `initialSensitivity`/`speechStartTimeoutMs` fields exist | api-reference; capabilities |
| VAD mode default | automatic VAD enabled by default; barge-in default `START_OF_ACTIVITY_INTERRUPTS` | api-reference |
| Manual VAD | `automaticActivityDetection.disabled: true` + client `activityStart`/`activityEnd`; pause flush via `audioStreamEnd` | capabilities |
| Transcription setup keys | `inputAudioTranscription`, `outputAudioTranscription` (each an `AudioTranscriptionConfig`) | api-reference; capabilities |
| Transcript carriers | user final: `serverContent.inputTranscription`; user interim: `serverContent.interimInputTranscription`; assistant: `serverContent.outputTranscription` (last segment precedes `generationComplete`/`interrupted`) | api-reference |
| Turn close | `serverContent.turnComplete`; generation done: `serverContent.generationComplete`; interrupted: `serverContent.interrupted` | api-reference |
| Text append (PARAPHRASE) | `clientContent {turns:[{role:"model"|"user", parts:[{text}]}], turnComplete: bool}` — mid-session OK; `turnComplete=true` also interrupts generation | capabilities; api-reference |
| systemInstruction mid-session update | NOT possible ("You cannot update the configuration while the connection is open.") | ai.google.dev/api/live |
| Tool round-trip | setup `tools[{function_declarations:[…]}]`; server `toolCall.functionCalls[]`; client `toolResponse.functionResponses[]` (matched by `id`); cancel: `toolCallCancellation.ids[]` | api-reference; tools |
| Async tools | `behavior: "NON_BLOCKING"` supported on `gemini-3.8-live`; `FunctionResponse.response.scheduling` ∈ {`INTERRUPT`,`WHEN_IDLE`,`SILENT`} | tools |
| Lifecycle | setup → `setupComplete`; ~10 min connection; goAway ~60 s ahead (`goAway.timeLeft`); auto-resume via `sessionResumption`/`SessionResumptionUpdate.{newHandle,resumable}`; token valid 2 h; resume-state window "typically around 10 minutes" | firebase; api-reference; session-management; best-practices; Agent Platform page |
| Compression | `contextWindowCompression {triggerTokens, slidingWindow:{targetTokens}}`; trigger default 80% of context window; targetTokens default triggerTokens/2; side effects: history loss + temporary latency spike | api-reference |
| Pricing (pinned model) | $0.005/min audio in, $0.018/min audio out; 25 audio tokens/sec | aistudio pricing; best-practices |
| Context window | 128k tokens (native audio models) | firebase; capabilities |

## Discovered issues

1. **Resumption-validity doc contradiction (official vs official):**
   aistudio says "Resumption tokens are valid for 2 hours after the last
   session terminates" (best-practices/session-management) while the Google
   Cloud Agent Platform page says "You can resume a previous session within
   24 hours" (start-manage-session). Pin the CONSERVATIVE 2 h bound (aistudio
   is the Gemini Developer API surface this repo targets); flag to 02/04.
2. **The ~10 min post-drop resume-state number is not on the primary
   Developer-API pages** — it appears only on the Agent Platform page and is
   hedged ("typically around 10 minutes"). C-O8's "~10 min" survives as
   best-effort, not a hard guarantee; the adapter's expired-handle fallback
   path must be treated as routinely exercised, not exceptional.
3. **Model-generation drift vs the plan brief's era:** the docs' current
   Live default is `gemini-3.8-live`; the Firebase page banner says
   "Gemini 2.5 models are deprecated or shut down", yet the models page
   still lists `gemini-2.5-flash-native-audio-preview-12-2025` as a Live
   model. C-O2 must pin `gemini-3.8-live`, not any 2.5 id.
4. **Transparent resumption (`SessionResumptionConfig.transparent` /
   `last_consumed_client_message_index`) is documented only on the Agent
   Platform + best-practices pages, NOT in the aistudio WebSockets API
   reference** — the reference's `SessionResumptionConfig` table lists only
   `handle`. If 02/04 wants message-replay indexing, it codes against a
   field absent from the primary wire reference — treat as best-effort and
   degrade to `newHandle`-only resumption.
5. **Protocol gap vs C-O1 event set — no dedicated client `Interrupt`
   message exists** (the client envelope is exactly setup/clientContent/
   realtimeInput/toolResponse). `Interrupt()` must synthesize the semantic
   via `clientContent` (documented as generation-interrupting) — an adapter
   mapping, not a native semantic. Conversely C-O1 has no event for
   `interactionStatus`/`waitingForInput`/`voiceActivity` signals; the
   adapter should drop them silently (they are Output-only diagnostics).
6. **`generationComplete` vs `turnComplete` divergence on 3.8:** "When
   model assumes realtime playback there will be delay between
   generation_complete and turn_complete that is caused by model waiting for
   playback to finish" (api-reference) — turn-BOOKKEEPING should key on
   `generationComplete`/`outputTranscription`, not `turnComplete`, or
   assistant rows lag playback; and for extended-thinking,
   "`turnComplete: true` does not indicate an idle session; check
   `interaction_status`" (capabilities). C-O1's EventTurnFinal (user side)
   is unaffected.
7. **No published RPM/RPD table for Live models on the Gemini Developer
   rate-limits page** as of retrieval date (§11) — rate-limit handling in
   02/01 cannot quote a number and must treat 429/RESOURCE_EXHAUSTED as an
   EventError with backoff.
8. **Output-transcription ordering has a partial hedge:** input
   transcription is explicitly unordered ("no guaranteed ordering") and
   output "no guaranteed exact ordering between transcriptions and other
   `modelTurn` output" — only the LAST-output-segment-before-close
   guarantee holds. C-O9's "segment-before-generationComplete" commit rule
   is safe; any interim assistant-row streaming must tolerate reordering
   vs audio.
