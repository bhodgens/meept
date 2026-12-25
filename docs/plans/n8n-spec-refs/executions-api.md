Executions | Connect | n8n Docs

# Executions

Operations about executions

### Retrieve all executions

get

/api/v1 /executions

Retrieve all executions from your instance.

Requires the `execution:list` API key scope.

Authorizations

X-N8N-API-KEY string Required

Query parameters

limit number · max: 250 Optional

The maximum number of items to return.

Default: `100` Example: `100`

cursor string Optional

Paginate by setting the cursor parameter to the nextCursor attribute returned by the previous request's response. Default value fetches the first "page" of the collection. See pagination for more detail.

includeData string · enum Optional

Whether or not to include the execution's detailed data

Default: `false` Possible values: `true` `false`

ignoreDataSizeLimit string · enum Optional

Whether to return the full execution data even if it exceeds the configured size limit (EXECUTIONS_DATA_MAX_DISPLAY_SIZE). Oversized executions are otherwise returned without their data.

Default: `false` Possible values: `true` `false`

redactExecutionData string · enum Optional

Whether to redact execution data. When `true`, execution output data is always redacted. When `false`, requests unredacted (revealed) data — requires the `execution:reveal` scope. When omitted, follows the workflow redaction policy.

Possible values: `true` `false`

status string · enum Optional

Status to filter the executions by

Possible values: `canceled` `crashed` `error` `new` `running` `success` `unknown` `waiting`

workflowId string Optional

Workflow to filter the executions by

Example: `1000`

projectId string Optional Example: `VmwOO9HeTEj20kxM`

startedAfter string · date-time Optional

Only return executions that started after this time

Example: `2024-01-01T00:00:00.000Z`

startedBefore string · date-time Optional

Only return executions that started before this time

Example: `2024-12-31T23:59:59.999Z`

Responses

Operation successful.

data object[] Required

nextCursor string · nullable Required

Paginate through executions by setting the cursor parameter to a nextCursor attribute returned by a previous request. Default value fetches the first "page" of the collection.

Example: `eyJsYXN0SWQiOiIxMDAwIiwibGltaXQiOjEwMH0=`

The request is invalid or provides malformed data.

Unauthorized

Forbidden

The specified resource was not found.

Too many requests.

```
GET /api/v1/executions HTTP/1.1
X-N8N-API-KEY: YOUR_API_KEY
Accept: */*

```

```
{
  "data": [
    {
      "id": "1000",
      "mode": "manual",
      "retryOf": "text",
      "retrySuccessId": "2",
      "status": "canceled",
      "startedAt": "2026-01-01T00:00:00.000Z",
      "stoppedAt": "2026-01-01T00:00:00.000Z",
      "workflowId": "1000",
      "waitTill": "2026-01-01T00:00:00.000Z",
      "storedAt": "db",
      "jsonSizeBytes": 0,
      "workflowVersionId": "text",
      "data": {
        "redactionInfo": {
          "isRedacted": true,
          "reason": "text",
          "canReveal": true
        },
        "ANY_ADDITIONAL_PROPERTY": "anything"
      },
      "workflowData": {
        "ANY_ADDITIONAL_PROPERTY": "anything"
      },
      "customData": {
        "ANY_ADDITIONAL_PROPERTY": "text"
      },
      "dataTooLargeToDisplay": true
    }
  ],
  "nextCursor": "eyJsYXN0SWQiOiIxMDAwIiwibGltaXQiOjEwMH0="
}
```

### Retrieve an execution

/api/v1 /executions/{executionId}

Retrieve an execution from your instance.

Requires the `execution:read` API key scope.

X-N8N-API-KEY string Required

executionId integer · min: 1 Required

The ID of the execution

Query parameters

includeData string · enum Optional

Whether or not to include the execution's detailed data

Default: `false` Possible values: `true` `false`

ignoreDataSizeLimit string · enum Optional

Whether to return the full execution data even if it exceeds the configured size limit (EXECUTIONS_DATA_MAX_DISPLAY_SIZE). Oversized executions are otherwise returned without their data.

Default: `false` Possible values: `true` `false`

redactExecutionData string · enum Optional

Whether to redact execution data. When `true`, execution output data is always redacted. When `false`, requests unredacted (revealed) data — requires the `execution:reveal` scope. When omitted, follows the workflow redaction policy.

Possible values: `true` `false`

Operation successful.

id string Required Example: `1000`

finished boolean Required Deprecated

Whether the execution ran to completion. Use `status` instead.

Example: `true`

mode string · enum Required Example: `manual` Possible values: `cli` `error` `integrated` `internal` `manual` `retry` `trigger` `webhook` `evaluation` `chat` `agent`

retryOf string · nullable Required

ID of the execution this one is a retry of.

retrySuccessId string · nullable Required

ID of the retry that succeeded, if this execution failed and a retry did not.

Example: `2`

status string · enum Required Possible values: `canceled` `crashed` `error` `new` `running` `success` `unknown` `waiting`

createdAt string · date-time Required

startedAt string · date-time · nullable Required

Null until the execution leaves the queue and starts running.

stoppedAt string · date-time · nullable Required

When the execution stopped. Null for the `new`, `running` and `unknown` statuses; a `waiting` execution has stopped its current run, so it has a value.

Always null. Soft-deleted executions are not returned.

workflowId string Required Example: `1000`

waitTill string · date-time · nullable Required

The time at which a waiting execution resumes.

storedAt string · enum Required

Possible values: `db` `fs` `s3` `az`

tracingContext object · nullable Required

W3C trace context propagated with the execution.

deduplicationKey string · nullable Required

Key used to stop a duplicate execution from being created.

jsonSizeBytes number Required

Size of the stored execution data in bytes. 0 means unknown.

Example: `0`

binaryDataSizeBytes number Required

Size of the stored binary data in bytes. 0 means unknown.

Example: `0`

workflowVersionId string · nullable Required

ID of the workflow version this execution ran.

usedPrivateCredentials boolean Required

Whether the execution used credentials that are not shared with the project.

Example: `false`

data object Optional

Detailed execution data. Only included when `includeData` is `true`.

customData object Optional

Execution metadata set by the workflow. Only included when `includeData` is `true`.

The workflow as it was saved when the execution ran. Only included when `includeData` is `true`. Older executions carry more fields than newer ones.

dataTooLargeToDisplay boolean Optional

Present and true when the execution data was larger than `EXECUTIONS_DATA_MAX_DISPLAY_SIZE`. `data` is then empty and `jsonSizeBytes` holds the real size. Use `ignoreDataSizeLimit` to read it anyway.

The request is invalid or provides malformed data.

Forbidden

Too many requests.

```
GET /api/v1/executions/{executionId} HTTP/1.1
X-N8N-API-KEY: YOUR_API_KEY
Accept: */*

```

```
{
  "id": "1000",
  "mode": "manual",
  "retryOf": "text",
  "retrySuccessId": "2",
  "status": "canceled",
  "createdAt": "2026-01-01T00:00:00.000Z",
  "startedAt": "2026-01-01T00:00:00.000Z",
  "stoppedAt": "2026-01-01T00:00:00.000Z",
  "deletedAt": "2026-01-01T00:00:00.000Z",
  "workflowId": "1000",
  "waitTill": "2026-01-01T00:00:00.000Z",
  "storedAt": "db",
  "tracingContext": {
    "traceparent": "text",
    "tracestate": "text"
  },
  "deduplicationKey": "text",
  "jsonSizeBytes": 0,
  "binaryDataSizeBytes": 0,
  "workflowVersionId": "text",
  "usedPrivateCredentials": false,
  "data": {
    "redactionInfo": {
      "isRedacted": true,
      "reason": "text",
      "canReveal": true
    },
    "ANY_ADDITIONAL_PROPERTY": "anything"
  },
  "customData": {
    "ANY_ADDITIONAL_PROPERTY": "text"
  },
  "workflowData": {
    "ANY_ADDITIONAL_PROPERTY": "anything"
  },
  "dataTooLargeToDisplay": true
}
```

### Delete an execution

/api/v1 /executions/{executionId}

Deletes an execution from your instance.

Requires the `execution:delete` API key scope.

The ID of the execution

Operation successful.

id number Required

ID of the deleted execution. This endpoint returns it as a number, where every other execution endpoint returns a string.

Example: `1000`

finished boolean Required Deprecated

Whether the execution ran to completion. Use `status` instead.

Example: `true`

mode string · enum Required Example: `manual` Possible values: `cli` `error` `integrated` `internal` `manual` `retry` `trigger` `webhook` `evaluation` `chat` `agent`

retryOf string · nullable Required

ID of the execution this one is a retry of.

retrySuccessId string · nullable Required

ID of the retry that succeeded, if this execution failed and a retry did not.

Example: `2`

status string · enum Required Possible values: `canceled` `crashed` `error` `new` `running` `success` `unknown` `waiting`

createdAt string · date-time Required

startedAt string · date-time · nullable Required

stoppedAt string · date-time · nullable Required

When the execution stopped. Null for the `new`, `running` and `unknown` statuses; a `waiting` execution has stopped its current run, so it has a value.

Always null. Soft-deleted executions are not returned.

workflowId string Required Example: `1000`

waitTill string · date-time · nullable Required

The time at which a waiting execution resumes.

storedAt string · enum Required

Possible values: `db` `fs` `s3` `az`

jsonSizeBytes number Required

binaryDataSizeBytes number Required

usedPrivateCredentials boolean Required

Example: `false`

Forbidden

delete/executions/{executionId}

```
DELETE /api/v1/executions/{executionId} HTTP/1.1
X-N8N-API-KEY: YOUR_API_KEY
Accept: */*

```

```
{
  "id": 1000,
  "mode": "manual",
  "retryOf": "text",
  "retrySuccessId": "2",
  "status": "canceled",
  "createdAt": "2026-01-01T00:00:00.000Z",
  "startedAt": "2026-01-01T00:00:00.000Z",
  "stoppedAt": "2026-01-01T00:00:00.000Z",
  "deletedAt": "2026-01-01T00:00:00.000Z",
  "workflowId": "1000",
  "waitTill": "2026-01-01T00:00:00.000Z",
  "storedAt": "db",
  "tracingContext": {
    "traceparent": "text",
    "tracestate": "text"
  },
  "deduplicationKey": "text",
  "jsonSizeBytes": 0,
  "binaryDataSizeBytes": 0,
  "workflowVersionId": "text",
  "usedPrivateCredentials": false
}
```

### Get execution tags

/api/v1 /executions/{executionId}/tags

Get annotation tags for an execution.

The ID of the execution

id string Read-only Required Example: `2tUt1wbLX592XDdX`

name string Required Example: `Production`

createdAt string · date-time Read-only Required

updatedAt string · date-time Read-only Required

```
GET /api/v1/executions/{executionId}/tags HTTP/1.1
X-N8N-API-KEY: YOUR_API_KEY
Accept: */*

```

```
[
  {
    "id": "2tUt1wbLX592XDdX",
    "name": "Production",
    "createdAt": "2026-01-01T00:00:00.000Z",
    "updatedAt": "2026-01-01T00:00:00.000Z"
  }
]
```

### Update tags of an execution

Update annotation tags of an execution.

id string Read-only Required Example: `2tUt1wbLX592XDdX`

name string Required Example: `Production`

createdAt string · date-time Read-only Required

```
PUT /api/v1/executions/{executionId}/tags HTTP/1.1
X-N8N-API-KEY: YOUR_API_KEY
Content-Type: application/json
Accept: */*
Content-Length: 27

[
  {
    "id": "2tUt1wbLX592XDdX"
  }
]
```

```
[
  {
    "id": "2tUt1wbLX592XDdX",
    "name": "Production",
    "createdAt": "2026-01-01T00:00:00.000Z",
    "updatedAt": "2026-01-01T00:00:00.000Z"
  }
]
```

### Stop multiple executions

Stop multiple executions from your instance based on filter criteria.

Requires the `execution:stop` API key scope.

Idempotency-Key string · min: 1 · max: 128 Optional

Safe retry key for this POST. Use 1 to 128 visible ASCII characters. The same key and the same request return the first successful response. A different request with this key returns 422. A retry while the first request is in progress returns 409.

Pattern: `^[\x21-\x7E]+$`

status string · enum[] · min: 1 Required

Array of execution statuses to stop. Must include at least one status.

Example: `["queued","running","waiting"]`

workflowId string Optional

Optional workflow ID to filter executions. If not provided, will stop executions across all accessible workflows. The literal value `all` has the same effect as omitting it.

Example: `2tUt1wbLX592XDdX`

Only stop executions that started after this time.

Example: `2024-01-01T00:00:00.000Z`

Only stop executions that started before this time.

Example: `2024-12-31T23:59:59.999Z`

stopped integer Required

Example: `5`

Unsupported media type.

```
POST /api/v1/executions/stop HTTP/1.1
X-N8N-API-KEY: YOUR_API_KEY
Content-Type: application/json
Accept: */*
Content-Length: 158

{
  "status": [
    "queued",
    "running",
    "waiting"
  ],
  "workflowId": "2tUt1wbLX592XDdX",
  "startedAfter": "2024-01-01T00:00:00.000Z",
  "startedBefore": "2024-12-31T23:59:59.999Z"
}
```

```
{
  "stopped": 5
}
```

### Stop an execution

/api/v1 /executions/{executionId}/stop

Stop an execution by id.

Requires the `execution:stop` API key scope.

executionId integer · min: 1 Required

The ID of the execution

Idempotency-Key string · min: 1 · max: 128 Optional

Safe retry key for this POST. Use 1 to 128 visible ASCII characters. The same key and the same request return the first successful response. A different request with this key returns 422. A retry while the first request is in progress returns 409.

Pattern: `^[\x21-\x7E]+$`

mode string · enum Required Example: `manual` Possible values: `cli` `error` `integrated` `internal` `manual` `retry` `trigger` `webhook` `evaluation` `chat` `agent`

startedAt string · date-time Required

The time at which the execution started.

stoppedAt string · date-time Optional

The time at which the execution stopped. Absent when no stop time was recorded.

finished boolean Required Deprecated

Whether the execution ran to completion. Use `status` instead.

Example: `false`

status string · enum Required Example: `canceled` Possible values: `canceled` `crashed` `error` `new` `running` `success` `unknown` `waiting`

The request is invalid or provides malformed data.

Forbidden

```
POST /api/v1/executions/{executionId}/stop HTTP/1.1
X-N8N-API-KEY: YOUR_API_KEY
Accept: */*

```

```
{
  "mode": "manual",
  "startedAt": "2026-01-01T00:00:00.000Z",
  "stoppedAt": "2026-01-01T00:00:00.000Z",
  "status": "canceled"
}
```

### Retry an execution

/api/v1 /executions/{executionId}/retry

Retry an execution from your instance.

Requires the `execution:retry` API key scope.

Idempotency-Key string · min: 1 · max: 128 Optional

Safe retry key for this POST. Use 1 to 128 visible ASCII characters. The same key and the same request return the first successful response. A different request with this key returns 422. A retry while the first request is in progress returns 409.

Pattern: `^[\x21-\x7E]+$`

Whether to load the currently saved workflow to execute instead of the one saved at the time of the execution. If set to true, it will retry with the latest version of the workflow.

Operation successful.

id string Required

ID of the new execution that the retry started.

Example: `1001`

mode string · enum Required Example: `retry` Possible values: `cli` `error` `integrated` `internal` `manual` `retry` `trigger` `webhook` `evaluation` `chat` `agent`

startedAt string · date-time · nullable Required

The time at which the new execution started.

workflowId string Required Example: `1000`

finished boolean Required Deprecated

Whether the execution ran to completion. Use `status` instead.

Example: `true`

retryOf string · nullable Required

ID of the execution this one is a retry of.

status string · enum Required Possible values: `canceled` `crashed` `error` `new` `running` `success` `unknown` `waiting`

The time at which a waiting execution resumes.

The workflow as it was saved when the original execution ran. `loadWorkflow` changes which workflow the retry runs, not what this field reports. Absent when the API key's user cannot read the executions of the workflow.

Execution metadata carried over from the original execution. Absent when the API key's user cannot read the executions of the workflow.

Where the execution data is stored.

The request is invalid or provides malformed data.

```
POST /api/v1/executions/{executionId}/retry HTTP/1.1
X-N8N-API-KEY: YOUR_API_KEY
Content-Type: application/json
Accept: */*
Content-Length: 21

{
  "loadWorkflow": true
}
```

```
{
  "id": "1001",
  "mode": "retry",
  "startedAt": "2026-01-01T00:00:00.000Z",
  "workflowId": "1000",
  "retryOf": "text",
  "status": "canceled",
  "waitTill": "2026-01-01T00:00:00.000Z",
  "data": {
    "redactionInfo": {
      "isRedacted": true,
      "reason": "text",
      "canReveal": true
    },
    "ANY_ADDITIONAL_PROPERTY": "anything"
  },
  "workflowData": {
    "ANY_ADDITIONAL_PROPERTY": "anything"
  },
  "customData": {
    "ANY_ADDITIONAL_PROPERTY": "text"
  },
  "annotation": {
    "id": 1,
    "vote": "up",
    "tags": [
      {
        "id": "text",
        "name": "text"
      }
    ]
  },
  "storedAt": "db"
}
```

Last updated 3 minutes ago

© 2026 n8n | All rights reserved