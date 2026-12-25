Workflows | Connect | n8n Docs

# Workflows

Operations about workflows

### Retrieve all workflows

get

/api/v1 Current n8n instance (self-hosted built-in playground)

/api/v1 /workflows

Retrieve all workflows from your instance.

Requires the `workflow:list` API key scope.

Authorizations

ApiKeyAuth

security-0

X-N8N-API-KEY string Required

Query parameters

offset number Optional

The number of items to skip before starting to collect the result set.

Default: `0` Example: `0`

limit number · max: 250 Optional

The maximum number of items to return.

Default: `100` Example: `100`

cursor string Optional

Paginate by setting the cursor parameter to the nextCursor attribute returned by the previous request's response. Default value fetches the first "page" of the collection. See pagination for more detail.

active string · enum Optional Possible values: `true` `false`

isArchived string · enum Optional

Whether the workflows are archived. Leave this parameter unset to return archived and non-archived workflows.

Possible values: `true` `false`

tags string Optional

name string Optional

projectId string Optional

excludePinnedData string · enum Optional Default: `false` Possible values: `true` `false`

includeParentFolder string · enum Optional

Whether to add `parentFolder` to each workflow. `parentFolder` holds the ID of the folder that contains the workflow, or is `null` at the project root.

Default: `false` Possible values: `true` `false`

sortBy string · enum Optional

Workflow field to sort by. The default is the workflow ID. Sorting by `name` ignores letter case.

Example: `updatedAt` Possible values: `id` `name` `createdAt` `updatedAt` `active` `isArchived` `triggerCount` `activeVersionId` `versionId` `versionCounter` `description` `sourceWorkflowId`

sortOrder string · enum Optional

`asc` sorts ascending and `desc` sorts descending. The default is `asc`.

Example: `desc` Possible values: `asc` `desc`

Responses

200

Operation successful.

data object[] Required

nextCursor string · nullable Required

The request is invalid or provides malformed data.

Unauthorized

Forbidden

Too many requests.

get/workflows

default-http

```
GET /api/v1/workflows HTTP/1.1
X-N8N-API-KEY: YOUR_API_KEY
Accept: */*

```

Operation successful.

```
{
  "data": [
    {
      "id": "text",
      "name": "text",
      "activeVersionId": "text",
      "createdAt": "2026-01-01T00:00:00.000Z",
      "updatedAt": "2026-01-01T00:00:00.000Z",
      "isArchived": true,
      "versionId": "text",
      "triggerCount": 1,
      "nodes": [
        {
          "id": "0f5532f9-36ba-4bef-86c7-30d607400b15",
          "name": "Jira",
          "webhookId": "text",
          "disabled": true,
          "notesInFlow": true,
          "notes": "text",
          "type": "n8n-nodes-base.jira",
          "typeVersion": 1,
          "executeOnce": false,
          "alwaysOutputData": false,
          "retryOnFail": false,
          "maxTries": 1,
          "waitBetweenTries": 1,
          "onError": "stopWorkflow",
          "position": [
            -100,
            80
          ],
          "parameters": {
            "ANY_ADDITIONAL_PROPERTY": "anything"
          },
          "credentials": {
            "jiraSoftwareCloudApi": {
              "name": "jiraApi"
            }
          },
          "customTelemetryTags": {
            "tag": [
              {
                "key": "text",
                "value": "text"
              }
            ]
          }
        }
      ],
      "connections": {
        "Jira": {
          "main": [
            [
              {
                "node": "Jira",
                "type": "main",
                "index": 0
              }
            ]
          ]
        }
      },
      "nodeGroups": [
        {
          "id": "9b1c8e2a-4d3f-4a6b-8c7d-1e2f3a4b5c6d",
          "name": "Data processing",
          "description": "Cleans and normalizes incoming records",
          "nodeIds": [
            "text"
          ]
        }
      ],
      "settings": {
        "saveExecutionProgress": true,
        "saveManualExecutions": true,
        "saveDataErrorExecution": "DEFAULT",
        "saveDataSuccessExecution": "DEFAULT",
        "executionTimeout": 3600,
        "errorWorkflow": "VzqKEW0ShTXA5vPj",
        "timezone": "America/New_York",
        "executionOrder": "v1",
        "binaryMode": "separate",
        "engineType": "v1",
        "callerPolicy": "workflowsFromSameOwner",
        "callerIds": "14, 18, 23",
        "timeSavedMode": "fixed",
        "timeSavedPerExecution": 1,
        "redactionPolicy": "non-manual",
        "redactCallerExecutions": true,
        "availableInMCP": false,
        "customTelemetryTags": [
          {
            "key": "text",
            "value": "text"
          }
        ],
        "credentialResolverId": "text"
      },
      "staticData": {
        "lastId": 1
      },
      "pinData": {},
      "meta": {
        "onboardingId": "text",
        "templateId": "text",
        "instanceId": "text",
        "templateCredsSetupCompleted": true
      },
      "tags": [
        {
          "id": "2tUt1wbLX592XDdX",
          "name": "Production",
          "createdAt": "2026-01-01T00:00:00.000Z",
          "updatedAt": "2026-01-01T00:00:00.000Z"
        }
      ],
      "shared": [
        {
          "role": "text",
          "workflowId": "text",
          "projectId": "text",
          "createdAt": "2026-01-01T00:00:00.000Z",
          "updatedAt": "2026-01-01T00:00:00.000Z"
        }
      ],
      "activeVersion": {
        "versionId": "text",
        "workflowId": "text",
        "nodes": [
          {
            "id": "0f5532f9-36ba-4bef-86c7-30d607400b15",
            "name": "Jira",
            "webhookId": "text",
            "disabled": true,
            "notesInFlow": true,
            "notes": "text",
            "type": "n8n-nodes-base.jira",
            "typeVersion": 1,
            "executeOnce": false,
            "alwaysOutputData": false,
            "retryOnFail": false,
            "maxTries": 1,
            "waitBetweenTries": 1,
            "onError": "stopWorkflow",
            "position": [
              -100,
              80
            ],
            "parameters": {
              "ANY_ADDITIONAL_PROPERTY": "anything"
            },
            "credentials": {
              "jiraSoftwareCloudApi": {
                "name": "jiraApi"
              }
            },
            "customTelemetryTags": {
              "tag": [
                {
                  "key": "text",
                  "value": "text"
                }
              ]
            }
          }
        ],
        "connections": {
          "Jira": {
            "main": [
              [
                {
                  "node": "Jira",
                  "type": "main",
                  "index": 0
                }
              ]
            ]
          }
        },
        "nodeGroups": [
          {
            "id": "9b1c8e2a-4d3f-4a6b-8c7d-1e2f3a4b5c6d",
            "name": "Data processing",
            "description": "Cleans and normalizes incoming records",
            "nodeIds": [
              "text"
            ]
          }
        ],
        "authors": "text",
        "name": "text",
        "description": "text",
        "autosaved": true,
        "createdAt": "2026-01-01T00:00:00.000Z",
        "updatedAt": "2026-01-01T00:00:00.000Z"
      },
      "parentFolder": {
        "id": "text"
      }
    }
  ],
  "nextCursor": "text"
}
```

### Create a workflow

/api/v1 /workflows

Create a workflow in your instance.

Requires the `workflow:create` API key scope.

ApiKeyAuth

X-N8N-API-KEY string Required

Header parameters

Idempotency-Key string · min: 1 · max: 128 Optional

Safe retry key for this POST. Use 1 to 128 visible ASCII characters. The same key and the same request return the first successful response. A different request with this key returns 422. A retry while the first request is in progress returns 409.

Pattern: `^[\x21-\x7E]+$`

id string Read-only Optional Example: `2tUt1wbLX592XDdX`

name string Required Example: `Workflow 1`

active boolean Read-only Optional Deprecated

Deprecated. Check whether `activeVersionId` is not null instead.

activeVersionId string · nullable Read-only Optional

createdAt string · date-time Read-only Optional

updatedAt string · date-time Read-only Optional

versionId string Read-only Optional

Current version identifier used for optimistic locking

triggerCount integer Read-only Optional

Number of active trigger nodes in the workflow

nodes object[] Required

Nodes that make up the workflow

connections object Required

Connections between nodes, keyed by source node name

Example: `{"Jira":{"main":[[{"node":"Jira","type":"main","index":0}]]}}`

Visual groupings of nodes shown as frames on the canvas

staticData any of Optional

Data the workflow keeps between executions

Example: `{"lastId":1}`

Pinned sample data for nodes, keyed by node name

Target project to create the workflow in. Defaults to the user's personal project.

Example: `VmwOO9HeTEj20kxM`

ID of the folder to place the workflow in. Omit or null to place at the project root.

Example: `X8ovzm8lTQjcXRZQ`

Workflow metadata such as template information

Accepted for compatibility and ignored. The owner share is derived from the target project.

Responses

Operation successful.

id string Required

name string Required

description string · nullable Required

active boolean Required Deprecated

Deprecated. Check whether `activeVersionId` is not null instead.

activeVersionId string · nullable Required

createdAt string · date-time Required

updatedAt string · date-time Required

isArchived boolean Required

versionId string Required

Example: `{"Jira":{"main":[[{"node":"Jira","type":"main","index":0}]]}}`

Example: `{"lastId":1}`

Folder the workflow was placed in, or null at the project root

The request is invalid or provides malformed data.

Forbidden

Conflict

Unsupported media type.

```
POST /api/v1/workflows HTTP/1.1
X-N8N-API-KEY: YOUR_API_KEY
Content-Type: application/json
Accept: */*
Content-Length: 1700

{
  "name": "Workflow 1",
  "nodes": [
    {
      "id": "0f5532f9-36ba-4bef-86c7-30d607400b15",
      "name": "Jira",
      "webhookId": "text",
      "disabled": true,
      "notesInFlow": true,
      "notes": "text",
      "type": "n8n-nodes-base.jira",
      "typeVersion": 1,
      "executeOnce": false,
      "alwaysOutputData": false,
      "retryOnFail": false,
      "maxTries": 1,
      "waitBetweenTries": 1,
      "onError": "stopWorkflow",
      "position": [
        -100,
        80
      ],
      "parameters": {
        "ANY_ADDITIONAL_PROPERTY": "anything"
      },
      "credentials": {
        "jiraSoftwareCloudApi": {
          "name": "jiraApi"
        }
      },
      "customTelemetryTags": {
        "tag": [
          {
            "key": "text",
            "value": "text"
          }
        ]
      },
      "extendsCredential": "text"
    }
  ],
  "connections": {
    "Jira": {
      "main": [
        [
          {
            "node": "Jira",
            "type": "main",
            "index": 0
          }
        ]
      ]
    }
  },
  "settings": {
    "saveExecutionProgress": true,
    "saveManualExecutions": true,
    "saveDataErrorExecution": "all",
    "saveDataSuccessExecution": "all",
    "executionTimeout": 3600,
    "errorWorkflow": "VzqKEW0ShTXA5vPj",
    "timezone": "America/New_York",
    "executionOrder": "v1",
    "binaryMode": "separate",
    "engineType": "v1",
    "callerPolicy": "workflowsFromSameOwner",
    "callerIds": "14, 18, 23",
    "timeSavedMode": "fixed",
    "timeSavedPerExecution": 1,
    "redactionPolicy": "non-manual",
    "redactCallerExecutions": true,
    "availableInMCP": false,
    "customTelemetryTags": [
      {
        "key": "text",
        "value": "text"
      }
    ],
    "credentialResolverId": "text"
  },
  "nodeGroups": [
    {
      "id": "9b1c8e2a-4d3f-4a6b-8c7d-1e2f3a4b5c6d",
      "name": "Data processing",
      "description": "Cleans and normalizes incoming records",
      "nodeIds": [
        "text"
      ]
    }
  ],
  "staticData": {
    "lastId": 1
  },
  "pinData": {
    "ANY_ADDITIONAL_PROPERTY": "anything"
  },
  "projectId": "VmwOO9HeTEj20kxM",
  "parentFolderId": "X8ovzm8lTQjcXRZQ",
  "shared": [
    {
      "role": "workflow:owner",
      "workflowId": "2tUt1wbLX592XDdX",
      "projectId": "2tUt1wbLX592XDdX",
      "project": {
        "name": "text",
        "ANY_ADDITIONAL_PROPERTY": "anything"
      }
    }
  ],
  "description": "My workflow description"
}
```

```
{
  "id": "text",
  "name": "text",
  "description": "text",
  "activeVersionId": "text",
  "createdAt": "2026-01-01T00:00:00.000Z",
  "updatedAt": "2026-01-01T00:00:00.000Z",
  "isArchived": true,
  "versionId": "text",
  "versionCounter": 1,
  "sourceWorkflowId": "text",
  "triggerCount": 1,
  "nodes": [
    {
      "id": "0f5532f9-36ba-4bef-86c7-30d607400b15",
      "name": "Jira",
      "webhookId": "text",
      "disabled": true,
      "notesInFlow": true,
      "notes": "text",
      "type": "n8n-nodes-base.jira",
      "typeVersion": 1,
      "executeOnce": false,
      "alwaysOutputData": false,
      "retryOnFail": false,
      "maxTries": 1,
      "waitBetweenTries": 1,
      "onError": "stopWorkflow",
      "position": [
        -100,
        80
      ],
      "parameters": {
        "ANY_ADDITIONAL_PROPERTY": "anything"
      },
      "credentials": {
        "jiraSoftwareCloudApi": {
          "name": "jiraApi"
        }
      },
      "customTelemetryTags": {
        "tag": [
          {
            "key": "text",
            "value": "text"
          }
        ]
      }
    }
  ],
  "connections": {
    "Jira": {
      "main": [
        [
          {
            "node": "Jira",
            "type": "main",
            "index": 0
          }
        ]
      ]
    }
  },
  "nodeGroups": [
    {
      "id": "9b1c8e2a-4d3f-4a6b-8c7d-1e2f3a4b5c6d",
      "name": "Data processing",
      "description": "Cleans and normalizes incoming records",
      "nodeIds": [
        "text"
      ]
    }
  ],
  "settings": {
    "saveExecutionProgress": true,
    "saveManualExecutions": true,
    "saveDataErrorExecution": "DEFAULT",
    "saveDataSuccessExecution": "DEFAULT",
    "executionTimeout": 3600,
    "errorWorkflow": "VzqKEW0ShTXA5vPj",
    "timezone": "America/New_York",
    "executionOrder": "v1",
    "binaryMode": "separate",
    "engineType": "v1",
    "callerPolicy": "workflowsFromSameOwner",
    "callerIds": "14, 18, 23",
    "timeSavedMode": "fixed",
    "timeSavedPerExecution": 1,
    "redactionPolicy": "non-manual",
    "redactCallerExecutions": true,
    "availableInMCP": false,
    "customTelemetryTags": [
      {
        "key": "text",
        "value": "text"
      }
    ],
    "credentialResolverId": "text"
  },
  "staticData": {
    "lastId": 1
  },
  "pinData": {},
  "meta": {
    "onboardingId": "text",
    "templateId": "text",
    "instanceId": "text",
    "templateCredsSetupCompleted": true
  },
  "tags": [
    {
      "id": "2tUt1wbLX592XDdX",
      "name": "Production",
      "createdAt": "2026-01-01T00:00:00.000Z",
      "updatedAt": "2026-01-01T00:00:00.000Z"
    }
  ],
  "shared": [
    {
      "role": "text",
      "workflowId": "text",
      "projectId": "text",
      "project": {
        "id": "VmwOO9HeTEj20kxM",
        "name": "Marketing",
        "type": "team",
        "icon": {
          "type": "emoji",
          "value": "text",
          "color": "text"
        },
        "description": "Workflows the marketing team owns.",
        "customTelemetryTags": [
          {
            "key": "text",
            "value": "text"
          }
        ],
        "creatorId": "f9a2cbb8-0b1e-4b64-9c1c-0d5f5f1f2a3b",
        "createdAt": "2026-01-01T00:00:00.000Z",
        "updatedAt": "2026-01-01T00:00:00.000Z"
      },
      "createdAt": "2026-01-01T00:00:00.000Z",
      "updatedAt": "2026-01-01T00:00:00.000Z"
    }
  ],
  "activeVersion": {
    "versionId": "text",
    "workflowId": "text",
    "nodes": [
      {
        "id": "0f5532f9-36ba-4bef-86c7-30d607400b15",
        "name": "Jira",
        "webhookId": "text",
        "disabled": true,
        "notesInFlow": true,
        "notes": "text",
        "type": "n8n-nodes-base.jira",
        "typeVersion": 1,
        "executeOnce": false,
        "alwaysOutputData": false,
        "retryOnFail": false,
        "maxTries": 1,
        "waitBetweenTries": 1,
        "onError": "stopWorkflow",
        "position": [
          -100,
          80
        ],
        "parameters": {
          "ANY_ADDITIONAL_PROPERTY": "anything"
        },
        "credentials": {
          "jiraSoftwareCloudApi": {
            "name": "jiraApi"
          }
        },
        "customTelemetryTags": {
          "tag": [
            {
              "key": "text",
              "value": "text"
            }
          ]
        }
      }
    ],
    "connections": {
      "Jira": {
        "main": [
          [
            {
              "node": "Jira",
              "type": "main",
              "index": 0
            }
          ]
        ]
      }
    },
    "nodeGroups": [
      {
        "id": "9b1c8e2a-4d3f-4a6b-8c7d-1e2f3a4b5c6d",
        "name": "Data processing",
        "description": "Cleans and normalizes incoming records",
        "nodeIds": [
          "text"
        ]
      }
    ],
    "authors": "text",
    "name": "text",
    "description": "text",
    "autosaved": true,
    "createdAt": "2026-01-01T00:00:00.000Z",
    "updatedAt": "2026-01-01T00:00:00.000Z",
    "workflowPublishHistory": [
      {
        "id": 1,
        "workflowId": "text",
        "versionId": "text",
        "event": "activated",
        "userId": "text",
        "createdAt": "2026-01-01T00:00:00.000Z"
      }
    ]
  },
  "parentFolder": {
    "id": "text",
    "name": "text",
    "parentFolderId": "text",
    "createdAt": "2026-01-01T00:00:00.000Z",
    "updatedAt": "2026-01-01T00:00:00.000Z"
  }
}
```

### Retrieve a workflow

/api/v1 /workflows/{workflowId}

Retrieve a workflow.

Requires the `workflow:read` API key scope.

X-N8N-API-KEY string Required

workflowId string Required

The ID of the workflow

Query parameters

excludePinnedData string · enum Optional Default: `false` Possible values: `true` `false`

Responses

Operation successful.

id string Required

name string Required

description string · nullable Required

active boolean Required Deprecated

Deprecated. Check whether `activeVersionId` is not null instead.

activeVersionId string · nullable Required

createdAt string · date-time Required

updatedAt string · date-time Required

isArchived boolean Required

versionId string Required

versionCounter number Required

nodes object[] Required

Nodes that make up the workflow

Connections between nodes, keyed by source node name

Example: `{"Jira":{"main":[[{"node":"Jira","type":"main","index":0}]]}}`

Visual groupings of nodes shown as frames on the canvas

Example: `{"lastId":1}`

pinData object · nullable Optional

Folder that contains the workflow, or null at the project root

The request is invalid or provides malformed data.

Forbidden

```
GET /api/v1/workflows/{workflowId} HTTP/1.1
X-N8N-API-KEY: YOUR_API_KEY
Accept: */*

```

```
{
  "id": "text",
  "name": "text",
  "description": "text",
  "activeVersionId": "text",
  "createdAt": "2026-01-01T00:00:00.000Z",
  "updatedAt": "2026-01-01T00:00:00.000Z",
  "isArchived": true,
  "versionId": "text",
  "versionCounter": 1,
  "sourceWorkflowId": "text",
  "triggerCount": 1,
  "nodes": [
    {
      "id": "0f5532f9-36ba-4bef-86c7-30d607400b15",
      "name": "Jira",
      "webhookId": "text",
      "disabled": true,
      "notesInFlow": true,
      "notes": "text",
      "type": "n8n-nodes-base.jira",
      "typeVersion": 1,
      "executeOnce": false,
      "alwaysOutputData": false,
      "retryOnFail": false,
      "maxTries": 1,
      "waitBetweenTries": 1,
      "onError": "stopWorkflow",
      "position": [
        -100,
        80
      ],
      "parameters": {
        "ANY_ADDITIONAL_PROPERTY": "anything"
      },
      "credentials": {
        "jiraSoftwareCloudApi": {
          "name": "jiraApi"
        }
      },
      "customTelemetryTags": {
        "tag": [
          {
            "key": "text",
            "value": "text"
          }
        ]
      }
    }
  ],
  "connections": {
    "Jira": {
      "main": [
        [
          {
            "node": "Jira",
            "type": "main",
            "index": 0
          }
        ]
      ]
    }
  },
  "nodeGroups": [
    {
      "id": "9b1c8e2a-4d3f-4a6b-8c7d-1e2f3a4b5c6d",
      "name": "Data processing",
      "description": "Cleans and normalizes incoming records",
      "nodeIds": [
        "text"
      ]
    }
  ],
  "settings": {
    "saveExecutionProgress": true,
    "saveManualExecutions": true,
    "saveDataErrorExecution": "DEFAULT",
    "saveDataSuccessExecution": "DEFAULT",
    "executionTimeout": 3600,
    "errorWorkflow": "VzqKEW0ShTXA5vPj",
    "timezone": "America/New_York",
    "executionOrder": "v1",
    "binaryMode": "separate",
    "engineType": "v1",
    "callerPolicy": "workflowsFromSameOwner",
    "callerIds": "14, 18, 23",
    "timeSavedMode": "fixed",
    "timeSavedPerExecution": 1,
    "redactionPolicy": "non-manual",
    "redactCallerExecutions": true,
    "availableInMCP": false,
    "customTelemetryTags": [
      {
        "key": "text",
        "value": "text"
      }
    ],
    "credentialResolverId": "text"
  },
  "staticData": {
    "lastId": 1
  },
  "pinData": {},
  "meta": {
    "onboardingId": "text",
    "templateId": "text",
    "instanceId": "text",
    "templateCredsSetupCompleted": true
  },
  "tags": [
    {
      "id": "2tUt1wbLX592XDdX",
      "name": "Production",
      "createdAt": "2026-01-01T00:00:00.000Z",
      "updatedAt": "2026-01-01T00:00:00.000Z"
    }
  ],
  "shared": [
    {
      "role": "text",
      "workflowId": "text",
      "projectId": "text",
      "project": {
        "id": "VmwOO9HeTEj20kxM",
        "name": "Marketing",
        "type": "team",
        "icon": {
          "type": "emoji",
          "value": "text",
          "color": "text"
        },
        "description": "Workflows the marketing team owns.",
        "customTelemetryTags": [
          {
            "key": "text",
            "value": "text"
          }
        ],
        "creatorId": "f9a2cbb8-0b1e-4b64-9c1c-0d5f5f1f2a3b",
        "createdAt": "2026-01-01T00:00:00.000Z",
        "updatedAt": "2026-01-01T00:00:00.000Z"
      },
      "createdAt": "2026-01-01T00:00:00.000Z",
      "updatedAt": "2026-01-01T00:00:00.000Z"
    }
  ],
  "activeVersion": {
    "versionId": "text",
    "workflowId": "text",
    "nodes": [
      {
        "id": "0f5532f9-36ba-4bef-86c7-30d607400b15",
        "name": "Jira",
        "webhookId": "text",
        "disabled": true,
        "notesInFlow": true,
        "notes": "text",
        "type": "n8n-nodes-base.jira",
        "typeVersion": 1,
        "executeOnce": false,
        "alwaysOutputData": false,
        "retryOnFail": false,
        "maxTries": 1,
        "waitBetweenTries": 1,
        "onError": "stopWorkflow",
        "position": [
          -100,
          80
        ],
        "parameters": {
          "ANY_ADDITIONAL_PROPERTY": "anything"
        },
        "credentials": {
          "jiraSoftwareCloudApi": {
            "name": "jiraApi"
          }
        },
        "customTelemetryTags": {
          "tag": [
            {
              "key": "text",
              "value": "text"
            }
          ]
        }
      }
    ],
    "connections": {
      "Jira": {
        "main": [
          [
            {
              "node": "Jira",
              "type": "main",
              "index": 0
            }
          ]
        ]
      }
    },
    "nodeGroups": [
      {
        "id": "9b1c8e2a-4d3f-4a6b-8c7d-1e2f3a4b5c6d",
        "name": "Data processing",
        "description": "Cleans and normalizes incoming records",
        "nodeIds": [
          "text"
        ]
      }
    ],
    "authors": "text",
    "name": "text",
    "description": "text",
    "autosaved": true,
    "createdAt": "2026-01-01T00:00:00.000Z",
    "updatedAt": "2026-01-01T00:00:00.000Z",
    "workflowPublishHistory": [
      {
        "id": 1,
        "workflowId": "text",
        "versionId": "text",
        "event": "activated",
        "userId": "text",
        "createdAt": "2026-01-01T00:00:00.000Z"
      }
    ]
  },
  "parentFolder": {
    "id": "text",
    "name": "text",
    "parentFolderId": "text",
    "createdAt": "2026-01-01T00:00:00.000Z",
    "updatedAt": "2026-01-01T00:00:00.000Z"
  }
}
```

### Update a workflow

/api/v1 /workflows/{workflowId}

Update a workflow. If the workflow is published, the updated version will be automatically re-published unless `publishIfActive` is set to `false`. Because that re-publication puts a new version live, it additionally requires the `workflow:activate` API key scope and the `workflow:publish` project permission. A caller without either can still save: the new version is stored as a draft and the response is a `403` naming the missing permission, leaving the published version live. Saving an unpublished workflow, or saving with `publishIfActive=false`, only needs `workflow:update`.

Requires the `workflow:update` API key scope.

workflowId string Required

publishIfActive string · enum Optional

Whether to publish the update if the workflow is currently published. Set to `false` to save the change as a draft on the existing published version instead of releasing it. Has no effect on a workflow that isn't currently published.

Default: `true` Possible values: `true` `false`

id string Read-only Optional Example: `2tUt1wbLX592XDdX`

name string Required Example: `Workflow 1`

active boolean Read-only Optional Deprecated

Deprecated. Check whether `activeVersionId` is not null instead.

activeVersionId string · nullable Read-only Optional

createdAt string · date-time Read-only Optional

updatedAt string · date-time Read-only Optional

Current version identifier used for optimistic locking

Number of active trigger nodes in the workflow

Nodes that make up the workflow

Example: `{"Jira":{"main":[[{"node":"Jira","type":"main","index":0}]]}}`

Visual groupings of nodes shown as frames on the canvas

Example: `{"lastId":1}`

ID of the folder to move the workflow into. Pass null to move it to the project root; omit to leave its current folder unchanged.

Accepted for compatibility and ignored. The owner share is derived from the target project.

Responses

Operation successful.

name string Required

description string · nullable Required

active boolean Required Deprecated

Deprecated. Check whether `activeVersionId` is not null instead.

activeVersionId string · nullable Required

createdAt string · date-time Required

updatedAt string · date-time Required

The request body is invalid, or the update changes a node that uses a credential the caller cannot access.

The update would re-publish the workflow, but the API key lacks `workflow:activate` or the caller lacks `workflow:publish` on the project. The update is still saved as a draft, named by `versionId`, and the published version stays live.

Conflict, e.g. re-publication blocked by an open workflow review (then `reason` and `workflowReviewRequestId` are present), re-publication of a version without an approved review when the instance or the project requires one (then `reason` is `review_required` and `versionId` names the draft), or a webhook path conflict. A blocked re-publication still saves the update as a draft. To save without publishing, set `publishIfActive=false`.

Unsupported media type.

```
PUT /api/v1/workflows/{workflowId} HTTP/1.1
X-N8N-API-KEY: YOUR_API_KEY
Content-Type: application/json
Accept: */*
Content-Length: 1669

{
  "name": "Workflow 1",
  "nodes": [
    {
      "id": "0f5532f9-36ba-4bef-86c7-30d607400b15",
      "name": "Jira",
      "webhookId": "text",
      "disabled": true,
      "notesInFlow": true,
      "notes": "text",
      "type": "n8n-nodes-base.jira",
      "typeVersion": 1,
      "executeOnce": false,
      "alwaysOutputData": false,
      "retryOnFail": false,
      "maxTries": 1,
      "waitBetweenTries": 1,
      "onError": "stopWorkflow",
      "position": [
        -100,
        80
      ],
      "parameters": {
        "ANY_ADDITIONAL_PROPERTY": "anything"
      },
      "credentials": {
        "jiraSoftwareCloudApi": {
          "name": "jiraApi"
        }
      },
      "customTelemetryTags": {
        "tag": [
          {
            "key": "text",
            "value": "text"
          }
        ]
      },
      "extendsCredential": "text"
    }
  ],
  "connections": {
    "Jira": {
      "main": [
        [
          {
            "node": "Jira",
            "type": "main",
            "index": 0
          }
        ]
      ]
    }
  },
  "settings": {
    "saveExecutionProgress": true,
    "saveManualExecutions": true,
    "saveDataErrorExecution": "all",
    "saveDataSuccessExecution": "all",
    "executionTimeout": 3600,
    "errorWorkflow": "VzqKEW0ShTXA5vPj",
    "timezone": "America/New_York",
    "executionOrder": "v1",
    "binaryMode": "separate",
    "engineType": "v1",
    "callerPolicy": "workflowsFromSameOwner",
    "callerIds": "14, 18, 23",
    "timeSavedMode": "fixed",
    "timeSavedPerExecution": 1,
    "redactionPolicy": "non-manual",
    "redactCallerExecutions": true,
    "availableInMCP": false,
    "customTelemetryTags": [
      {
        "key": "text",
        "value": "text"
      }
    ],
    "credentialResolverId": "text"
  },
  "nodeGroups": [
    {
      "id": "9b1c8e2a-4d3f-4a6b-8c7d-1e2f3a4b5c6d",
      "name": "Data processing",
      "description": "Cleans and normalizes incoming records",
      "nodeIds": [
        "text"
      ]
    }
  ],
  "staticData": {
    "lastId": 1
  },
  "pinData": {
    "ANY_ADDITIONAL_PROPERTY": "anything"
  },
  "parentFolderId": "X8ovzm8lTQjcXRZQ",
  "shared": [
    {
      "role": "workflow:owner",
      "workflowId": "2tUt1wbLX592XDdX",
      "projectId": "2tUt1wbLX592XDdX",
      "project": {
        "name": "text",
        "ANY_ADDITIONAL_PROPERTY": "anything"
      }
    }
  ],
  "description": "My workflow description"
}
```

```
{
  "id": "text",
  "name": "text",
  "description": "text",
  "activeVersionId": "text",
  "createdAt": "2026-01-01T00:00:00.000Z",
  "updatedAt": "2026-01-01T00:00:00.000Z",
  "isArchived": true,
  "versionId": "text",
  "versionCounter": 1,
  "sourceWorkflowId": "text",
  "triggerCount": 1,
  "nodes": [
    {
      "id": "0f5532f9-36ba-4bef-86c7-30d607400b15",
      "name": "Jira",
      "webhookId": "text",
      "disabled": true,
      "notesInFlow": true,
      "notes": "text",
      "type": "n8n-nodes-base.jira",
      "typeVersion": 1,
      "executeOnce": false,
      "alwaysOutputData": false,
      "retryOnFail": false,
      "maxTries": 1,
      "waitBetweenTries": 1,
      "onError": "stopWorkflow",
      "position": [
        -100,
        80
      ],
      "parameters": {
        "ANY_ADDITIONAL_PROPERTY": "anything"
      },
      "credentials": {
        "jiraSoftwareCloudApi": {
          "name": "jiraApi"
        }
      },
      "customTelemetryTags": {
        "tag": [
          {
            "key": "text",
            "value": "text"
          }
        ]
      }
    }
  ],
  "connections": {
    "Jira": {
      "main": [
        [
          {
            "node": "Jira",
            "type": "main",
            "index": 0
          }
        ]
      ]
    }
  },
  "nodeGroups": [
    {
      "id": "9b1c8e2a-4d3f-4a6b-8c7d-1e2f3a4b5c6d",
      "name": "Data processing",
      "description": "Cleans and normalizes incoming records",
      "nodeIds": [
        "text"
      ]
    }
  ],
  "settings": {
    "saveExecutionProgress": true,
    "saveManualExecutions": true,
    "saveDataErrorExecution": "DEFAULT",
    "saveDataSuccessExecution": "DEFAULT",
    "executionTimeout": 3600,
    "errorWorkflow": "VzqKEW0ShTXA5vPj",
    "timezone": "America/New_York",
    "executionOrder": "v1",
    "binaryMode": "separate",
    "engineType": "v1",
    "callerPolicy": "workflowsFromSameOwner",
    "callerIds": "14, 18, 23",
    "timeSavedMode": "fixed",
    "timeSavedPerExecution": 1,
    "redactionPolicy": "non-manual",
    "redactCallerExecutions": true,
    "availableInMCP": false,
    "customTelemetryTags": [
      {
        "key": "text",
        "value": "text"
      }
    ],
    "credentialResolverId": "text"
  },
  "staticData": {
    "lastId": 1
  },
  "pinData": {},
  "meta": {
    "onboardingId": "text",
    "templateId": "text",
    "instanceId": "text",
    "templateCredsSetupCompleted": true
  },
  "tags": [
    {
      "id": "2tUt1wbLX592XDdX",
      "name": "Production",
      "createdAt": "2026-01-01T00:00:00.000Z",
      "updatedAt": "2026-01-01T00:00:00.000Z"
    }
  ],
  "activeVersion": {
    "versionId": "text",
    "workflowId": "text",
    "nodes": [
      {
        "id": "0f5532f9-36ba-4bef-86c7-30d607400b15",
        "name": "Jira",
        "webhookId": "text",
        "disabled": true,
        "notesInFlow": true,
        "notes": "text",
        "type": "n8n-nodes-base.jira",
        "typeVersion": 1,
        "executeOnce": false,
        "alwaysOutputData": false,
        "retryOnFail": false,
        "maxTries": 1,
        "waitBetweenTries": 1,
        "onError": "stopWorkflow",
        "position": [
          -100,
          80
        ],
        "parameters": {
          "ANY_ADDITIONAL_PROPERTY": "anything"
        },
        "credentials": {
          "jiraSoftwareCloudApi": {
            "name": "jiraApi"
          }
        },
        "customTelemetryTags": {
          "tag": [
            {
              "key": "text",
              "value": "text"
            }
          ]
        }
      }
    ],
    "connections": {
      "Jira": {
        "main": [
          [
            {
              "node": "Jira",
              "type": "main",
              "index": 0
            }
          ]
        ]
      }
    },
    "nodeGroups": [
      {
        "id": "9b1c8e2a-4d3f-4a6b-8c7d-1e2f3a4b5c6d",
        "name": "Data processing",
        "description": "Cleans and normalizes incoming records",
        "nodeIds": [
          "text"
        ]
      }
    ],
    "authors": "text",
    "name": "text",
    "description": "text",
    "autosaved": true,
    "createdAt": "2026-01-01T00:00:00.000Z",
    "updatedAt": "2026-01-01T00:00:00.000Z",
    "workflowPublishHistory": [
      {
        "id": 1,
        "workflowId": "text",
        "versionId": "text",
        "event": "activated",
        "userId": "text",
        "createdAt": "2026-01-01T00:00:00.000Z"
      }
    ]
  }
}
```

### Delete a workflow

Delete a workflow.

Requires the `workflow:delete` API key scope.

Operation successful.

name string Required

description string · nullable Required

active boolean Required Deprecated

Deprecated. Check whether `activeVersionId` is not null instead.

activeVersionId string · nullable Required

createdAt string · date-time Required

updatedAt string · date-time Required

Example: `{"Jira":{"main":[[{"node":"Jira","type":"main","index":0}]]}}`

Example: `{"lastId":1}`

```
DELETE /api/v1/workflows/{workflowId} HTTP/1.1
X-N8N-API-KEY: YOUR_API_KEY
Accept: */*

```

```
{
  "id": "text",
  "name": "text",
  "description": "text",
  "activeVersionId": "text",
  "createdAt": "2026-01-01T00:00:00.000Z",
  "updatedAt": "2026-01-01T00:00:00.000Z",
  "isArchived": true,
  "versionId": "text",
  "versionCounter": 1,
  "sourceWorkflowId": "text",
  "triggerCount": 1,
  "nodes": [
    {
      "id": "0f5532f9-36ba-4bef-86c7-30d607400b15",
      "name": "Jira",
      "webhookId": "text",
      "disabled": true,
      "notesInFlow": true,
      "notes": "text",
      "type": "n8n-nodes-base.jira",
      "typeVersion": 1,
      "executeOnce": false,
      "alwaysOutputData": false,
      "retryOnFail": false,
      "maxTries": 1,
      "waitBetweenTries": 1,
      "onError": "stopWorkflow",
      "position": [
        -100,
        80
      ],
      "parameters": {
        "ANY_ADDITIONAL_PROPERTY": "anything"
      },
      "credentials": {
        "jiraSoftwareCloudApi": {
          "name": "jiraApi"
        }
      },
      "customTelemetryTags": {
        "tag": [
          {
            "key": "text",
            "value": "text"
          }
        ]
      }
    }
  ],
  "connections": {
    "Jira": {
      "main": [
        [
          {
            "node": "Jira",
            "type": "main",
            "index": 0
          }
        ]
      ]
    }
  },
  "nodeGroups": [
    {
      "id": "9b1c8e2a-4d3f-4a6b-8c7d-1e2f3a4b5c6d",
      "name": "Data processing",
      "description": "Cleans and normalizes incoming records",
      "nodeIds": [
        "text"
      ]
    }
  ],
  "settings": {
    "saveExecutionProgress": true,
    "saveManualExecutions": true,
    "saveDataErrorExecution": "DEFAULT",
    "saveDataSuccessExecution": "DEFAULT",
    "executionTimeout": 3600,
    "errorWorkflow": "VzqKEW0ShTXA5vPj",
    "timezone": "America/New_York",
    "executionOrder": "v1",
    "binaryMode": "separate",
    "engineType": "v1",
    "callerPolicy": "workflowsFromSameOwner",
    "callerIds": "14, 18, 23",
    "timeSavedMode": "fixed",
    "timeSavedPerExecution": 1,
    "redactionPolicy": "non-manual",
    "redactCallerExecutions": true,
    "availableInMCP": false,
    "customTelemetryTags": [
      {
        "key": "text",
        "value": "text"
      }
    ],
    "credentialResolverId": "text"
  },
  "staticData": {
    "lastId": 1
  },
  "pinData": {},
  "meta": {
    "onboardingId": "text",
    "templateId": "text",
    "instanceId": "text",
    "templateCredsSetupCompleted": true
  },
  "tags": [
    {
      "id": "2tUt1wbLX592XDdX",
      "name": "Production",
      "createdAt": "2026-01-01T00:00:00.000Z",
      "updatedAt": "2026-01-01T00:00:00.000Z"
    }
  ],
  "shared": [
    {
      "role": "text",
      "workflowId": "text",
      "projectId": "text",
      "project": {
        "id": "VmwOO9HeTEj20kxM",
        "name": "Marketing",
        "type": "team",
        "icon": {
          "type": "emoji",
          "value": "text",
          "color": "text"
        },
        "description": "Workflows the marketing team owns.",
        "customTelemetryTags": [
          {
            "key": "text",
            "value": "text"
          }
        ],
        "creatorId": "f9a2cbb8-0b1e-4b64-9c1c-0d5f5f1f2a3b",
        "createdAt": "2026-01-01T00:00:00.000Z",
        "updatedAt": "2026-01-01T00:00:00.000Z"
      },
      "createdAt": "2026-01-01T00:00:00.000Z",
      "updatedAt": "2026-01-01T00:00:00.000Z"
    }
  ],
  "activeVersion": {
    "versionId": "text",
    "workflowId": "text",
    "nodes": [
      {
        "id": "0f5532f9-36ba-4bef-86c7-30d607400b15",
        "name": "Jira",
        "webhookId": "text",
        "disabled": true,
        "notesInFlow": true,
        "notes": "text",
        "type": "n8n-nodes-base.jira",
        "typeVersion": 1,
        "executeOnce": false,
        "alwaysOutputData": false,
        "retryOnFail": false,
        "maxTries": 1,
        "waitBetweenTries": 1,
        "onError": "stopWorkflow",
        "position": [
          -100,
          80
        ],
        "parameters": {
          "ANY_ADDITIONAL_PROPERTY": "anything"
        },
        "credentials": {
          "jiraSoftwareCloudApi": {
            "name": "jiraApi"
          }
        },
        "customTelemetryTags": {
          "tag": [
            {
              "key": "text",
              "value": "text"
            }
          ]
        }
      }
    ],
    "connections": {
      "Jira": {
        "main": [
          [
            {
              "node": "Jira",
              "type": "main",
              "index": 0
            }
          ]
        ]
      }
    },
    "nodeGroups": [
      {
        "id": "9b1c8e2a-4d3f-4a6b-8c7d-1e2f3a4b5c6d",
        "name": "Data processing",
        "description": "Cleans and normalizes incoming records",
        "nodeIds": [
          "text"
        ]
      }
    ],
    "authors": "text",
    "name": "text",
    "description": "text",
    "autosaved": true,
    "createdAt": "2026-01-01T00:00:00.000Z",
    "updatedAt": "2026-01-01T00:00:00.000Z",
    "workflowPublishHistory": [
      {
        "id": 1,
        "workflowId": "text",
        "versionId": "text",
        "event": "activated",
        "userId": "text",
        "createdAt": "2026-01-01T00:00:00.000Z"
      }
    ]
  }
}
```

### Archive a workflow

/api/v1 /workflows/{workflowId}/archive

Soft-deletes a workflow by archiving it. Idempotent: archiving an already archived workflow returns 200 with the current workflow.

Requires the `workflow:delete` API key scope.

The ID of the workflow

Responses

Operation successful.

name string Required

description string · nullable Required

active boolean Required Deprecated

Deprecated. Check whether `activeVersionId` is not null instead.

activeVersionId string · nullable Required

createdAt string · date-time Required

updatedAt string · date-time Required

Nodes that make up the workflow

Example: `{"Jira":{"main":[[{"node":"Jira","type":"main","index":0}]]}}`

Example: `{"lastId":1}`

```
POST /api/v1/workflows/{workflowId}/archive HTTP/1.1
X-N8N-API-KEY: YOUR_API_KEY
Accept: */*

```

```
{
  "id": "text",
  "name": "text",
  "description": "text",
  "activeVersionId": "text",
  "createdAt": "2026-01-01T00:00:00.000Z",
  "updatedAt": "2026-01-01T00:00:00.000Z",
  "isArchived": true,
  "versionId": "text",
  "versionCounter": 1,
  "sourceWorkflowId": "text",
  "triggerCount": 1,
  "nodes": [
    {
      "id": "0f5532f9-36ba-4bef-86c7-30d607400b15",
      "name": "Jira",
      "webhookId": "text",
      "disabled": true,
      "notesInFlow": true,
      "notes": "text",
      "type": "n8n-nodes-base.jira",
      "typeVersion": 1,
      "executeOnce": false,
      "alwaysOutputData": false,
      "retryOnFail": false,
      "maxTries": 1,
      "waitBetweenTries": 1,
      "onError": "stopWorkflow",
      "position": [
        -100,
        80
      ],
      "parameters": {
        "ANY_ADDITIONAL_PROPERTY": "anything"
      },
      "credentials": {
        "jiraSoftwareCloudApi": {
          "name": "jiraApi"
        }
      },
      "customTelemetryTags": {
        "tag": [
          {
            "key": "text",
            "value": "text"
          }
        ]
      }
    }
  ],
  "connections": {
    "Jira": {
      "main": [
        [
          {
            "node": "Jira",
            "type": "main",
            "index": 0
          }
        ]
      ]
    }
  },
  "nodeGroups": [
    {
      "id": "9b1c8e2a-4d3f-4a6b-8c7d-1e2f3a4b5c6d",
      "name": "Data processing",
      "description": "Cleans and normalizes incoming records",
      "nodeIds": [
        "text"
      ]
    }
  ],
  "settings": {
    "saveExecutionProgress": true,
    "saveManualExecutions": true,
    "saveDataErrorExecution": "DEFAULT",
    "saveDataSuccessExecution": "DEFAULT",
    "executionTimeout": 3600,
    "errorWorkflow": "VzqKEW0ShTXA5vPj",
    "timezone": "America/New_York",
    "executionOrder": "v1",
    "binaryMode": "separate",
    "engineType": "v1",
    "callerPolicy": "workflowsFromSameOwner",
    "callerIds": "14, 18, 23",
    "timeSavedMode": "fixed",
    "timeSavedPerExecution": 1,
    "redactionPolicy": "non-manual",
    "redactCallerExecutions": true,
    "availableInMCP": false,
    "customTelemetryTags": [
      {
        "key": "text",
        "value": "text"
      }
    ],
    "credentialResolverId": "text"
  },
  "staticData": {
    "lastId": 1
  },
  "pinData": {},
  "meta": {
    "onboardingId": "text",
    "templateId": "text",
    "instanceId": "text",
    "templateCredsSetupCompleted": true
  },
  "tags": [
    {
      "id": "2tUt1wbLX592XDdX",
      "name": "Production",
      "createdAt": "2026-01-01T00:00:00.000Z",
      "updatedAt": "2026-01-01T00:00:00.000Z"
    }
  ],
  "shared": [
    {
      "role": "text",
      "workflowId": "text",
      "projectId": "text",
      "project": {
        "id": "VmwOO9HeTEj20kxM",
        "name": "Marketing",
        "type": "team",
        "icon": {
          "type": "emoji",
          "value": "text",
          "color": "text"
        },
        "description": "Workflows the marketing team owns.",
        "customTelemetryTags": [
          {
            "key": "text",
            "value": "text"
          }
        ],
        "creatorId": "f9a2cbb8-0b1e-4b64-9c1c-0d5f5f1f2a3b",
        "createdAt": "2026-01-01T00:00:00.000Z",
        "updatedAt": "2026-01-01T00:00:00.000Z"
      },
      "createdAt": "2026-01-01T00:00:00.000Z",
      "updatedAt": "2026-01-01T00:00:00.000Z"
    }
  ],
  "activeVersion": {
    "versionId": "text",
    "workflowId": "text",
    "nodes": [
      {
        "id": "0f5532f9-36ba-4bef-86c7-30d607400b15",
        "name": "Jira",
        "webhookId": "text",
        "disabled": true,
        "notesInFlow": true,
        "notes": "text",
        "type": "n8n-nodes-base.jira",
        "typeVersion": 1,
        "executeOnce": false,
        "alwaysOutputData": false,
        "retryOnFail": false,
        "maxTries": 1,
        "waitBetweenTries": 1,
        "onError": "stopWorkflow",
        "position": [
          -100,
          80
        ],
        "parameters": {
          "ANY_ADDITIONAL_PROPERTY": "anything"
        },
        "credentials": {
          "jiraSoftwareCloudApi": {
            "name": "jiraApi"
          }
        },
        "customTelemetryTags": {
          "tag": [
            {
              "key": "text",
              "value": "text"
            }
          ]
        }
      }
    ],
    "connections": {
      "Jira": {
        "main": [
          [
            {
              "node": "Jira",
              "type": "main",
              "index": 0
            }
          ]
        ]
      }
    },
    "nodeGroups": [
      {
        "id": "9b1c8e2a-4d3f-4a6b-8c7d-1e2f3a4b5c6d",
        "name": "Data processing",
        "description": "Cleans and normalizes incoming records",
        "nodeIds": [
          "text"
        ]
      }
    ],
    "authors": "text",
    "name": "text",
    "description": "text",
    "autosaved": true,
    "createdAt": "2026-01-01T00:00:00.000Z",
    "updatedAt": "2026-01-01T00:00:00.000Z",
    "workflowPublishHistory": [
      {
        "id": 1,
        "workflowId": "text",
        "versionId": "text",
        "event": "activated",
        "userId": "text",
        "createdAt": "2026-01-01T00:00:00.000Z"
      }
    ]
  }
}
```

### Unarchive a workflow

Restores an archived workflow.

Requires the `workflow:delete` API key scope.

activeVersionId string · nullable Required

```
POST /api/v1/workflows/{workflowId}/unarchive HTTP/1.1
X-N8N-API-KEY: YOUR_API_KEY
Accept: */*

```

```
{
  "id": "text",
  "name": "text",
  "description": "text",
  "activeVersionId": "text",
  "createdAt": "2026-01-01T00:00:00.000Z",
  "updatedAt": "2026-01-01T00:00:00.000Z",
  "isArchived": true,
  "versionId": "text",
  "versionCounter": 1,
  "sourceWorkflowId": "text",
  "triggerCount": 1,
  "nodes": [
    {
      "id": "0f5532f9-36ba-4bef-86c7-30d607400b15",
      "name": "Jira",
      "webhookId": "text",
      "disabled": true,
      "notesInFlow": true,
      "notes": "text",
      "type": "n8n-nodes-base.jira",
      "typeVersion": 1,
      "executeOnce": false,
      "alwaysOutputData": false,
      "retryOnFail": false,
      "maxTries": 1,
      "waitBetweenTries": 1,
      "onError": "stopWorkflow",
      "position": [
        -100,
        80
      ],
      "parameters": {
        "ANY_ADDITIONAL_PROPERTY": "anything"
      },
      "credentials": {
        "jiraSoftwareCloudApi": {
          "name": "jiraApi"
        }
      },
      "customTelemetryTags": {
        "tag": [
          {
            "key": "text",
            "value": "text"
          }
        ]
      }
    }
  ],
  "connections": {
    "Jira": {
      "main": [
        [
          {
            "node": "Jira",
            "type": "main",
            "index": 0
          }
        ]
      ]
    }
  },
  "nodeGroups": [
    {
      "id": "9b1c8e2a-4d3f-4a6b-8c7d-1e2f3a4b5c6d",
      "name": "Data processing",
      "description": "Cleans and normalizes incoming records",
      "nodeIds": [
        "text"
      ]
    }
  ],
  "settings": {
    "saveExecutionProgress": true,
    "saveManualExecutions": true,
    "saveDataErrorExecution": "DEFAULT",
    "saveDataSuccessExecution": "DEFAULT",
    "executionTimeout": 3600,
    "errorWorkflow": "VzqKEW0ShTXA5vPj",
    "timezone": "America/New_York",
    "executionOrder": "v1",
    "binaryMode": "separate",
    "engineType": "v1",
    "callerPolicy": "workflowsFromSameOwner",
    "callerIds": "14, 18, 23",
    "timeSavedMode": "fixed",
    "timeSavedPerExecution": 1,
    "redactionPolicy": "non-manual",
    "redactCallerExecutions": true,
    "availableInMCP": false,
    "customTelemetryTags": [
      {
        "key": "text",
        "value": "text"
      }
    ],
    "credentialResolverId": "text"
  },
  "staticData": {
    "lastId": 1
  },
  "pinData": {},
  "meta": {
    "onboardingId": "text",
    "templateId": "text",
    "instanceId": "text",
    "templateCredsSetupCompleted": true
  },
  "tags": [
    {
      "id": "2tUt1wbLX592XDdX",
      "name": "Production",
      "createdAt": "2026-01-01T00:00:00.000Z",
      "updatedAt": "2026-01-01T00:00:00.000Z"
    }
  ],
  "shared": [
    {
      "role": "text",
      "workflowId": "text",
      "projectId": "text",
      "project": {
        "id": "VmwOO9HeTEj20kxM",
        "name": "Marketing",
        "type": "team",
        "icon": {
          "type": "emoji",
          "value": "text",
          "color": "text"
        },
        "description": "Workflows the marketing team owns.",
        "customTelemetryTags": [
          {
            "key": "text",
            "value": "text"
          }
        ],
        "creatorId": "f9a2cbb8-0b1e-4b64-9c1c-0d5f5f1f2a3b",
        "createdAt": "2026-01-01T00:00:00.000Z",
        "updatedAt": "2026-01-01T00:00:00.000Z"
      },
      "createdAt": "2026-01-01T00:00:00.000Z",
      "updatedAt": "2026-01-01T00:00:00.000Z"
    }
  ],
  "activeVersion": {
    "versionId": "text",
    "workflowId": "text",
    "nodes": [
      {
        "id": "0f5532f9-36ba-4bef-86c7-30d607400b15",
        "name": "Jira",
        "webhookId": "text",
        "disabled": true,
        "notesInFlow": true,
        "notes": "text",
        "type": "n8n-nodes-base.jira",
        "typeVersion": 1,
        "executeOnce": false,
        "alwaysOutputData": false,
        "retryOnFail": false,
        "maxTries": 1,
        "waitBetweenTries": 1,
        "onError": "stopWorkflow",
        "position": [
          -100,
          80
        ],
        "parameters": {
          "ANY_ADDITIONAL_PROPERTY": "anything"
        },
        "credentials": {
          "jiraSoftwareCloudApi": {
            "name": "jiraApi"
          }
        },
        "customTelemetryTags": {
          "tag": [
            {
              "key": "text",
              "value": "text"
            }
          ]
        }
      }
    ],
    "connections": {
      "Jira": {
        "main": [
          [
            {
              "node": "Jira",
              "type": "main",
              "index": 0
            }
          ]
        ]
      }
    },
    "nodeGroups": [
      {
        "id": "9b1c8e2a-4d3f-4a6b-8c7d-1e2f3a4b5c6d",
        "name": "Data processing",
        "description": "Cleans and normalizes incoming records",
        "nodeIds": [
          "text"
        ]
      }
    ],
    "authors": "text",
    "name": "text",
    "description": "text",
    "autosaved": true,
    "createdAt": "2026-01-01T00:00:00.000Z",
    "updatedAt": "2026-01-01T00:00:00.000Z",
    "workflowPublishHistory": [
      {
        "id": 1,
        "workflowId": "text",
        "versionId": "text",
        "event": "activated",
        "userId": "text",
        "createdAt": "2026-01-01T00:00:00.000Z"
      }
    ]
  }
}
```

### Transfer a workflow to another project

Transfer a workflow to another project.

Requires the `workflow:move` API key scope.

Unsupported media type.

```
PUT /api/v1/workflows/{workflowId}/transfer HTTP/1.1
X-N8N-API-KEY: YOUR_API_KEY
Content-Type: application/json
Accept: */*
Content-Length: 31

{
  "destinationProjectId": "text"
}
```

### Publish a workflow

/api/v1 /workflows/{workflowId}/publish

Publish a workflow. In n8n v1, this action was termed activating a workflow. n8n can activate the triggers in the background. To check that the triggers are active, call `GET /workflows/{workflowId}/publication-status`.

Requires the `workflow:activate` API key scope.

versionId string Optional

The specific version ID to publish. If not provided, the latest version is used.

Optional name for the workflow version during publication

name string Required

description string · nullable Required

active boolean Required Deprecated

Deprecated. Check whether `activeVersionId` is not null instead.

activeVersionId string · nullable Required

createdAt string · date-time Required

updatedAt string · date-time Required

Nodes that make up the workflow

Example: `{"Jira":{"main":[[{"node":"Jira","type":"main","index":0}]]}}`

Example: `{"lastId":1}`

The request is invalid or provides malformed data.

Conflict, e.g. publication blocked by an open workflow review (then `reason` and `workflowReviewRequestId` are present), publication of a version without an approved review when the instance or the project requires one (then `reason` is `review_required` and `versionId` is present), or a webhook path conflict.

Unsupported media type.

post/workflows/{workflowId}/publish

```
POST /api/v1/workflows/{workflowId}/publish HTTP/1.1
X-N8N-API-KEY: YOUR_API_KEY
Content-Type: application/json
Accept: */*
Content-Length: 55

{
  "versionId": "text",
  "name": "text",
  "description": "text"
}
```

```
{
  "id": "text",
  "name": "text",
  "description": "text",
  "activeVersionId": "text",
  "createdAt": "2026-01-01T00:00:00.000Z",
  "updatedAt": "2026-01-01T00:00:00.000Z",
  "isArchived": true,
  "versionId": "text",
  "versionCounter": 1,
  "sourceWorkflowId": "text",
  "triggerCount": 1,
  "nodes": [
    {
      "id": "0f5532f9-36ba-4bef-86c7-30d607400b15",
      "name": "Jira",
      "webhookId": "text",
      "disabled": true,
      "notesInFlow": true,
      "notes": "text",
      "type": "n8n-nodes-base.jira",
      "typeVersion": 1,
      "executeOnce": false,
      "alwaysOutputData": false,
      "retryOnFail": false,
      "maxTries": 1,
      "waitBetweenTries": 1,
      "onError": "stopWorkflow",
      "position": [
        -100,
        80
      ],
      "parameters": {
        "ANY_ADDITIONAL_PROPERTY": "anything"
      },
      "credentials": {
        "jiraSoftwareCloudApi": {
          "name": "jiraApi"
        }
      },
      "customTelemetryTags": {
        "tag": [
          {
            "key": "text",
            "value": "text"
          }
        ]
      }
    }
  ],
  "connections": {
    "Jira": {
      "main": [
        [
          {
            "node": "Jira",
            "type": "main",
            "index": 0
          }
        ]
      ]
    }
  },
  "nodeGroups": [
    {
      "id": "9b1c8e2a-4d3f-4a6b-8c7d-1e2f3a4b5c6d",
      "name": "Data processing",
      "description": "Cleans and normalizes incoming records",
      "nodeIds": [
        "text"
      ]
    }
  ],
  "settings": {
    "saveExecutionProgress": true,
    "saveManualExecutions": true,
    "saveDataErrorExecution": "DEFAULT",
    "saveDataSuccessExecution": "DEFAULT",
    "executionTimeout": 3600,
    "errorWorkflow": "VzqKEW0ShTXA5vPj",
    "timezone": "America/New_York",
    "executionOrder": "v1",
    "binaryMode": "separate",
    "engineType": "v1",
    "callerPolicy": "workflowsFromSameOwner",
    "callerIds": "14, 18, 23",
    "timeSavedMode": "fixed",
    "timeSavedPerExecution": 1,
    "redactionPolicy": "non-manual",
    "redactCallerExecutions": true,
    "availableInMCP": false,
    "customTelemetryTags": [
      {
        "key": "text",
        "value": "text"
      }
    ],
    "credentialResolverId": "text"
  },
  "staticData": {
    "lastId": 1
  },
  "pinData": {},
  "meta": {
    "onboardingId": "text",
    "templateId": "text",
    "instanceId": "text",
    "templateCredsSetupCompleted": true
  },
  "tags": [
    {
      "id": "2tUt1wbLX592XDdX",
      "name": "Production",
      "createdAt": "2026-01-01T00:00:00.000Z",
      "updatedAt": "2026-01-01T00:00:00.000Z"
    }
  ],
  "activeVersion": {
    "versionId": "text",
    "workflowId": "text",
    "nodes": [
      {
        "id": "0f5532f9-36ba-4bef-86c7-30d607400b15",
        "name": "Jira",
        "webhookId": "text",
        "disabled": true,
        "notesInFlow": true,
        "notes": "text",
        "type": "n8n-nodes-base.jira",
        "typeVersion": 1,
        "executeOnce": false,
        "alwaysOutputData": false,
        "retryOnFail": false,
        "maxTries": 1,
        "waitBetweenTries": 1,
        "onError": "stopWorkflow",
        "position": [
          -100,
          80
        ],
        "parameters": {
          "ANY_ADDITIONAL_PROPERTY": "anything"
        },
        "credentials": {
          "jiraSoftwareCloudApi": {
            "name": "jiraApi"
          }
        },
        "customTelemetryTags": {
          "tag": [
            {
              "key": "text",
              "value": "text"
            }
          ]
        }
      }
    ],
    "connections": {
      "Jira": {
        "main": [
          [
            {
              "node": "Jira",
              "type": "main",
              "index": 0
            }
          ]
        ]
      }
    },
    "nodeGroups": [
      {
        "id": "9b1c8e2a-4d3f-4a6b-8c7d-1e2f3a4b5c6d",
        "name": "Data processing",
        "description": "Cleans and normalizes incoming records",
        "nodeIds": [
          "text"
        ]
      }
    ],
    "authors": "text",
    "name": "text",
    "description": "text",
    "autosaved": true,
    "createdAt": "2026-01-01T00:00:00.000Z",
    "updatedAt": "2026-01-01T00:00:00.000Z",
    "workflowPublishHistory": [
      {
        "id": 1,
        "workflowId": "text",
        "versionId": "text",
        "event": "activated",
        "userId": "text",
        "createdAt": "2026-01-01T00:00:00.000Z"
      }
    ]
  }
}
```

### Unpublish a workflow

/api/v1 /workflows/{workflowId}/unpublish

Unpublish a workflow. In n8n v1, this action was termed deactivating a workflow.

Requires the `workflow:deactivate` API key scope.

Responses

Operation successful.

name string Required

description string · nullable Required

active boolean Required Deprecated

Deprecated. Check whether `activeVersionId` is not null instead.

activeVersionId string · nullable Required

createdAt string · date-time Required

updatedAt string · date-time Required

Nodes that make up the workflow

Example: `{"Jira":{"main":[[{"node":"Jira","type":"main","index":0}]]}}`

Visual groupings of nodes shown as frames on the canvas

Example: `{"lastId":1}`

```
POST /api/v1/workflows/{workflowId}/unpublish HTTP/1.1
X-N8N-API-KEY: YOUR_API_KEY
Accept: */*

```

```
{
  "id": "text",
  "name": "text",
  "description": "text",
  "activeVersionId": "text",
  "createdAt": "2026-01-01T00:00:00.000Z",
  "updatedAt": "2026-01-01T00:00:00.000Z",
  "isArchived": true,
  "versionId": "text",
  "versionCounter": 1,
  "sourceWorkflowId": "text",
  "triggerCount": 1,
  "nodes": [
    {
      "id": "0f5532f9-36ba-4bef-86c7-30d607400b15",
      "name": "Jira",
      "webhookId": "text",
      "disabled": true,
      "notesInFlow": true,
      "notes": "text",
      "type": "n8n-nodes-base.jira",
      "typeVersion": 1,
      "executeOnce": false,
      "alwaysOutputData": false,
      "retryOnFail": false,
      "maxTries": 1,
      "waitBetweenTries": 1,
      "onError": "stopWorkflow",
      "position": [
        -100,
        80
      ],
      "parameters": {
        "ANY_ADDITIONAL_PROPERTY": "anything"
      },
      "credentials": {
        "jiraSoftwareCloudApi": {
          "name": "jiraApi"
        }
      },
      "customTelemetryTags": {
        "tag": [
          {
            "key": "text",
            "value": "text"
          }
        ]
      }
    }
  ],
  "connections": {
    "Jira": {
      "main": [
        [
          {
            "node": "Jira",
            "type": "main",
            "index": 0
          }
        ]
      ]
    }
  },
  "nodeGroups": [
    {
      "id": "9b1c8e2a-4d3f-4a6b-8c7d-1e2f3a4b5c6d",
      "name": "Data processing",
      "description": "Cleans and normalizes incoming records",
      "nodeIds": [
        "text"
      ]
    }
  ],
  "settings": {
    "saveExecutionProgress": true,
    "saveManualExecutions": true,
    "saveDataErrorExecution": "DEFAULT",
    "saveDataSuccessExecution": "DEFAULT",
    "executionTimeout": 3600,
    "errorWorkflow": "VzqKEW0ShTXA5vPj",
    "timezone": "America/New_York",
    "executionOrder": "v1",
    "binaryMode": "separate",
    "engineType": "v1",
    "callerPolicy": "workflowsFromSameOwner",
    "callerIds": "14, 18, 23",
    "timeSavedMode": "fixed",
    "timeSavedPerExecution": 1,
    "redactionPolicy": "non-manual",
    "redactCallerExecutions": true,
    "availableInMCP": false,
    "customTelemetryTags": [
      {
        "key": "text",
        "value": "text"
      }
    ],
    "credentialResolverId": "text"
  },
  "staticData": {
    "lastId": 1
  },
  "pinData": {},
  "meta": {
    "onboardingId": "text",
    "templateId": "text",
    "instanceId": "text",
    "templateCredsSetupCompleted": true
  },
  "tags": [
    {
      "id": "2tUt1wbLX592XDdX",
      "name": "Production",
      "createdAt": "2026-01-01T00:00:00.000Z",
      "updatedAt": "2026-01-01T00:00:00.000Z"
    }
  ],
  "shared": [
    {
      "role": "text",
      "workflowId": "text",
      "projectId": "text",
      "project": {
        "id": "VmwOO9HeTEj20kxM",
        "name": "Marketing",
        "type": "team",
        "icon": {
          "type": "emoji",
          "value": "text",
          "color": "text"
        },
        "description": "Workflows the marketing team owns.",
        "customTelemetryTags": [
          {
            "key": "text",
            "value": "text"
          }
        ],
        "creatorId": "f9a2cbb8-0b1e-4b64-9c1c-0d5f5f1f2a3b",
        "createdAt": "2026-01-01T00:00:00.000Z",
        "updatedAt": "2026-01-01T00:00:00.000Z"
      },
      "createdAt": "2026-01-01T00:00:00.000Z",
      "updatedAt": "2026-01-01T00:00:00.000Z"
    }
  ],
  "activeVersion": {
    "versionId": "text",
    "workflowId": "text",
    "nodes": [
      {
        "id": "0f5532f9-36ba-4bef-86c7-30d607400b15",
        "name": "Jira",
        "webhookId": "text",
        "disabled": true,
        "notesInFlow": true,
        "notes": "text",
        "type": "n8n-nodes-base.jira",
        "typeVersion": 1,
        "executeOnce": false,
        "alwaysOutputData": false,
        "retryOnFail": false,
        "maxTries": 1,
        "waitBetweenTries": 1,
        "onError": "stopWorkflow",
        "position": [
          -100,
          80
        ],
        "parameters": {
          "ANY_ADDITIONAL_PROPERTY": "anything"
        },
        "credentials": {
          "jiraSoftwareCloudApi": {
            "name": "jiraApi"
          }
        },
        "customTelemetryTags": {
          "tag": [
            {
              "key": "text",
              "value": "text"
            }
          ]
        }
      }
    ],
    "connections": {
      "Jira": {
        "main": [
          [
            {
              "node": "Jira",
              "type": "main",
              "index": 0
            }
          ]
        ]
      }
    },
    "nodeGroups": [
      {
        "id": "9b1c8e2a-4d3f-4a6b-8c7d-1e2f3a4b5c6d",
        "name": "Data processing",
        "description": "Cleans and normalizes incoming records",
        "nodeIds": [
          "text"
        ]
      }
    ],
    "authors": "text",
    "name": "text",
    "description": "text",
    "autosaved": true,
    "createdAt": "2026-01-01T00:00:00.000Z",
    "updatedAt": "2026-01-01T00:00:00.000Z",
    "workflowPublishHistory": [
      {
        "id": 1,
        "workflowId": "text",
        "versionId": "text",
        "event": "activated",
        "userId": "text",
        "createdAt": "2026-01-01T00:00:00.000Z"
      }
    ]
  }
}
```

### Publish a workflow

/api/v1 /workflows/{workflowId}/activate

Deprecated: use POST /workflows/{id}/publish instead. Publish a workflow. In n8n v1, this action was termed activating a workflow.

Requires the `workflow:activate` API key scope.

The specific version ID to activate or publish. If not provided, the latest version is used.

Optional name for the workflow version during activation.

Optional description for the workflow version during activation.

name string Required

description string · nullable Required

Deprecated. Check whether `activeVersionId` is not null instead.

activeVersionId string · nullable Required

createdAt string · date-time Required

updatedAt string · date-time Required

Nodes that make up the workflow

Example: `{"Jira":{"main":[[{"node":"Jira","type":"main","index":0}]]}}`

Example: `{"lastId":1}`

The request is invalid or provides malformed data.

Conflict, e.g. publication blocked by an open workflow review (then `reason` and `workflowReviewRequestId` are present), publication of a version without an approved review when the instance or the project requires one (then `reason` is `review_required` and `versionId` is present), or a webhook path conflict.

Unsupported media type.

```
POST /api/v1/workflows/{workflowId}/activate HTTP/1.1
X-N8N-API-KEY: YOUR_API_KEY
Content-Type: application/json
Accept: */*
Content-Length: 55

{
  "versionId": "text",
  "name": "text",
  "description": "text"
}
```

```
{
  "id": "text",
  "name": "text",
  "description": "text",
  "activeVersionId": "text",
  "createdAt": "2026-01-01T00:00:00.000Z",
  "updatedAt": "2026-01-01T00:00:00.000Z",
  "isArchived": true,
  "versionId": "text",
  "versionCounter": 1,
  "sourceWorkflowId": "text",
  "triggerCount": 1,
  "nodes": [
    {
      "id": "0f5532f9-36ba-4bef-86c7-30d607400b15",
      "name": "Jira",
      "webhookId": "text",
      "disabled": true,
      "notesInFlow": true,
      "notes": "text",
      "type": "n8n-nodes-base.jira",
      "typeVersion": 1,
      "executeOnce": false,
      "alwaysOutputData": false,
      "retryOnFail": false,
      "maxTries": 1,
      "waitBetweenTries": 1,
      "onError": "stopWorkflow",
      "position": [
        -100,
        80
      ],
      "parameters": {
        "ANY_ADDITIONAL_PROPERTY": "anything"
      },
      "credentials": {
        "jiraSoftwareCloudApi": {
          "name": "jiraApi"
        }
      },
      "customTelemetryTags": {
        "tag": [
          {
            "key": "text",
            "value": "text"
          }
        ]
      }
    }
  ],
  "connections": {
    "Jira": {
      "main": [
        [
          {
            "node": "Jira",
            "type": "main",
            "index": 0
          }
        ]
      ]
    }
  },
  "nodeGroups": [
    {
      "id": "9b1c8e2a-4d3f-4a6b-8c7d-1e2f3a4b5c6d",
      "name": "Data processing",
      "description": "Cleans and normalizes incoming records",
      "nodeIds": [
        "text"
      ]
    }
  ],
  "settings": {
    "saveExecutionProgress": true,
    "saveManualExecutions": true,
    "saveDataErrorExecution": "DEFAULT",
    "saveDataSuccessExecution": "DEFAULT",
    "executionTimeout": 3600,
    "errorWorkflow": "VzqKEW0ShTXA5vPj",
    "timezone": "America/New_York",
    "executionOrder": "v1",
    "binaryMode": "separate",
    "engineType": "v1",
    "callerPolicy": "workflowsFromSameOwner",
    "callerIds": "14, 18, 23",
    "timeSavedMode": "fixed",
    "timeSavedPerExecution": 1,
    "redactionPolicy": "non-manual",
    "redactCallerExecutions": true,
    "availableInMCP": false,
    "customTelemetryTags": [
      {
        "key": "text",
        "value": "text"
      }
    ],
    "credentialResolverId": "text"
  },
  "staticData": {
    "lastId": 1
  },
  "pinData": {},
  "meta": {
    "onboardingId": "text",
    "templateId": "text",
    "instanceId": "text",
    "templateCredsSetupCompleted": true
  },
  "tags": [
    {
      "id": "2tUt1wbLX592XDdX",
      "name": "Production",
      "createdAt": "2026-01-01T00:00:00.000Z",
      "updatedAt": "2026-01-01T00:00:00.000Z"
    }
  ],
  "activeVersion": {
    "versionId": "text",
    "workflowId": "text",
    "nodes": [
      {
        "id": "0f5532f9-36ba-4bef-86c7-30d607400b15",
        "name": "Jira",
        "webhookId": "text",
        "disabled": true,
        "notesInFlow": true,
        "notes": "text",
        "type": "n8n-nodes-base.jira",
        "typeVersion": 1,
        "executeOnce": false,
        "alwaysOutputData": false,
        "retryOnFail": false,
        "maxTries": 1,
        "waitBetweenTries": 1,
        "onError": "stopWorkflow",
        "position": [
          -100,
          80
        ],
        "parameters": {
          "ANY_ADDITIONAL_PROPERTY": "anything"
        },
        "credentials": {
          "jiraSoftwareCloudApi": {
            "name": "jiraApi"
          }
        },
        "customTelemetryTags": {
          "tag": [
            {
              "key": "text",
              "value": "text"
            }
          ]
        }
      }
    ],
    "connections": {
      "Jira": {
        "main": [
          [
            {
              "node": "Jira",
              "type": "main",
              "index": 0
            }
          ]
        ]
      }
    },
    "nodeGroups": [
      {
        "id": "9b1c8e2a-4d3f-4a6b-8c7d-1e2f3a4b5c6d",
        "name": "Data processing",
        "description": "Cleans and normalizes incoming records",
        "nodeIds": [
          "text"
        ]
      }
    ],
    "authors": "text",
    "name": "text",
    "description": "text",
    "autosaved": true,
    "createdAt": "2026-01-01T00:00:00.000Z",
    "updatedAt": "2026-01-01T00:00:00.000Z",
    "workflowPublishHistory": [
      {
        "id": 1,
        "workflowId": "text",
        "versionId": "text",
        "event": "activated",
        "userId": "text",
        "createdAt": "2026-01-01T00:00:00.000Z"
      }
    ]
  }
}
```

### Deactivate a workflow

post

/api/v1 /workflows/{workflowId}/deactivate

Deprecated: use POST /workflows/{id}/unpublish instead. Deactivate a workflow.

Requires the `workflow:deactivate` API key scope.

security-0

X-N8N-API-KEY string Required

Path parameters

workflowId string Required

The ID of the workflow

Responses

Operation successful.

id string Required

name string Required

description string · nullable Required

active boolean Required Deprecated

Deprecated. Check whether `activeVersionId` is not null instead.

activeVersionId string · nullable Required

createdAt string · date-time Required

updatedAt string · date-time Required

isArchived boolean Required

versionId string Required

versionCounter number Required

triggerCount number Required

nodes object[] Required

Nodes that make up the workflow

connections object Required

Connections between nodes, keyed by source node name

Example: `{"Jira":{"main":[[{"node":"Jira","type":"main","index":0}]]}}`

nodeGroups object[] Required

Visual groupings of nodes shown as frames on the canvas

Data the workflow keeps between executions

Example: `{"lastId":1}`

Forbidden

```
POST /api/v1/workflows/{workflowId}/deactivate HTTP/1.1
X-N8N-API-KEY: YOUR_API_KEY
Accept: */*

```

```
{
  "id": "text",
  "name": "text",
  "description": "text",
  "activeVersionId": "text",
  "createdAt": "2026-01-01T00:00:00.000Z",
  "updatedAt": "2026-01-01T00:00:00.000Z",
  "isArchived": true,
  "versionId": "text",
  "versionCounter": 1,
  "sourceWorkflowId": "text",
  "triggerCount": 1,
  "nodes": [
    {
      "id": "0f5532f9-36ba-4bef-86c7-30d607400b15",
      "name": "Jira",
      "webhookId": "text",
      "disabled": true,
      "notesInFlow": true,
      "notes": "text",
      "type": "n8n-nodes-base.jira",
      "typeVersion": 1,
      "executeOnce": false,
      "alwaysOutputData": false,
      "retryOnFail": false,
      "maxTries": 1,
      "waitBetweenTries": 1,
      "onError": "stopWorkflow",
      "position": [
        -100,
        80
      ],
      "parameters": {
        "ANY_ADDITIONAL_PROPERTY": "anything"
      },
      "credentials": {
        "jiraSoftwareCloudApi": {
          "name": "jiraApi"
        }
      },
      "customTelemetryTags": {
        "tag": [
          {
            "key": "text",
            "value": "text"
          }
        ]
      }
    }
  ],
  "connections": {
    "Jira": {
      "main": [
        [
          {
            "node": "Jira",
            "type": "main",
            "index": 0
          }
        ]
      ]
    }
  },
  "nodeGroups": [
    {
      "id": "9b1c8e2a-4d3f-4a6b-8c7d-1e2f3a4b5c6d",
      "name": "Data processing",
      "description": "Cleans and normalizes incoming records",
      "nodeIds": [
        "text"
      ]
    }
  ],
  "settings": {
    "saveExecutionProgress": true,
    "saveManualExecutions": true,
    "saveDataErrorExecution": "DEFAULT",
    "saveDataSuccessExecution": "DEFAULT",
    "executionTimeout": 3600,
    "errorWorkflow": "VzqKEW0ShTXA5vPj",
    "timezone": "America/New_York",
    "executionOrder": "v1",
    "binaryMode": "separate",
    "engineType": "v1",
    "callerPolicy": "workflowsFromSameOwner",
    "callerIds": "14, 18, 23",
    "timeSavedMode": "fixed",
    "timeSavedPerExecution": 1,
    "redactionPolicy": "non-manual",
    "redactCallerExecutions": true,
    "availableInMCP": false,
    "customTelemetryTags": [
      {
        "key": "text",
        "value": "text"
      }
    ],
    "credentialResolverId": "text"
  },
  "staticData": {
    "lastId": 1
  },
  "pinData": {},
  "meta": {
    "onboardingId": "text",
    "templateId": "text",
    "instanceId": "text",
    "templateCredsSetupCompleted": true
  },
  "tags": [
    {
      "id": "2tUt1wbLX592XDdX",
      "name": "Production",
      "createdAt": "2026-01-01T00:00:00.000Z",
      "updatedAt": "2026-01-01T00:00:00.000Z"
    }
  ],
  "shared": [
    {
      "role": "text",
      "workflowId": "text",
      "projectId": "text",
      "project": {
        "id": "VmwOO9HeTEj20kxM",
        "name": "Marketing",
        "type": "team",
        "icon": {
          "type": "emoji",
          "value": "text",
          "color": "text"
        },
        "description": "Workflows the marketing team owns.",
        "customTelemetryTags": [
          {
            "key": "text",
            "value": "text"
          }
        ],
        "creatorId": "f9a2cbb8-0b1e-4b64-9c1c-0d5f5f1f2a3b",
        "createdAt": "2026-01-01T00:00:00.000Z",
        "updatedAt": "2026-01-01T00:00:00.000Z"
      },
      "createdAt": "2026-01-01T00:00:00.000Z",
      "updatedAt": "2026-01-01T00:00:00.000Z"
    }
  ],
  "activeVersion": {
    "versionId": "text",
    "workflowId": "text",
    "nodes": [
      {
        "id": "0f5532f9-36ba-4bef-86c7-30d607400b15",
        "name": "Jira",
        "webhookId": "text",
        "disabled": true,
        "notesInFlow": true,
        "notes": "text",
        "type": "n8n-nodes-base.jira",
        "typeVersion": 1,
        "executeOnce": false,
        "alwaysOutputData": false,
        "retryOnFail": false,
        "maxTries": 1,
        "waitBetweenTries": 1,
        "onError": "stopWorkflow",
        "position": [
          -100,
          80
        ],
        "parameters": {
          "ANY_ADDITIONAL_PROPERTY": "anything"
        },
        "credentials": {
          "jiraSoftwareCloudApi": {
            "name": "jiraApi"
          }
        },
        "customTelemetryTags": {
          "tag": [
            {
              "key": "text",
              "value": "text"
            }
          ]
        }
      }
    ],
    "connections": {
      "Jira": {
        "main": [
          [
            {
              "node": "Jira",
              "type": "main",
              "index": 0
            }
          ]
        ]
      }
    },
    "nodeGroups": [
      {
        "id": "9b1c8e2a-4d3f-4a6b-8c7d-1e2f3a4b5c6d",
        "name": "Data processing",
        "description": "Cleans and normalizes incoming records",
        "nodeIds": [
          "text"
        ]
      }
    ],
    "authors": "text",
    "name": "text",
    "description": "text",
    "autosaved": true,
    "createdAt": "2026-01-01T00:00:00.000Z",
    "updatedAt": "2026-01-01T00:00:00.000Z",
    "workflowPublishHistory": [
      {
        "id": 1,
        "workflowId": "text",
        "versionId": "text",
        "event": "activated",
        "userId": "text",
        "createdAt": "2026-01-01T00:00:00.000Z"
      }
    ]
  }
}
```

### Retrieve workflow version history

/api/v1 /workflows/{workflowId}/history

Returns a paginated list of workflow versions (version IDs and metadata) for a workflow.

Requires the `workflow:read` API key scope.

limit number · max: 250 Optional

The maximum number of items to return.

Default: `100` Example: `100`

Paginate by setting the cursor parameter to the nextCursor attribute returned by the previous request's response. Default value fetches the first "page" of the collection. See pagination for more detail.

The request is invalid or provides malformed data.

```
GET /api/v1/workflows/{workflowId}/history HTTP/1.1
X-N8N-API-KEY: YOUR_API_KEY
Accept: */*

```

```
{
  "data": [
    {
      "versionId": "text",
      "workflowId": "text",
      "authors": "text",
      "name": "text",
      "description": "text",
      "createdAt": "2026-01-01T00:00:00.000Z",
      "updatedAt": "2026-01-01T00:00:00.000Z"
    }
  ],
  "nextCursor": "text"
}
```

### Retrieve a workflow version

Retrieve a single version of a workflow from its version history.

nodes object[] Required

Example: `{"Jira":{"main":[[{"node":"Jira","type":"main","index":0}]]}}`

name string · nullable Required

```
GET /api/v1/workflows/{workflowId}/versions/{workflowVersionId} HTTP/1.1
X-N8N-API-KEY: YOUR_API_KEY
Accept: */*

```

```
{
  "versionId": "text",
  "workflowId": "text",
  "nodes": [
    {
      "id": "0f5532f9-36ba-4bef-86c7-30d607400b15",
      "name": "Jira",
      "webhookId": "text",
      "disabled": true,
      "notesInFlow": true,
      "notes": "text",
      "type": "n8n-nodes-base.jira",
      "typeVersion": 1,
      "executeOnce": false,
      "alwaysOutputData": false,
      "retryOnFail": false,
      "maxTries": 1,
      "waitBetweenTries": 1,
      "onError": "stopWorkflow",
      "position": [
        -100,
        80
      ],
      "parameters": {
        "ANY_ADDITIONAL_PROPERTY": "anything"
      },
      "credentials": {
        "jiraSoftwareCloudApi": {
          "name": "jiraApi"
        }
      },
      "customTelemetryTags": {
        "tag": [
          {
            "key": "text",
            "value": "text"
          }
        ]
      }
    }
  ],
  "connections": {
    "Jira": {
      "main": [
        [
          {
            "node": "Jira",
            "type": "main",
            "index": 0
          }
        ]
      ]
    }
  },
  "nodeGroups": [
    {
      "id": "9b1c8e2a-4d3f-4a6b-8c7d-1e2f3a4b5c6d",
      "name": "Data processing",
      "description": "Cleans and normalizes incoming records",
      "nodeIds": [
        "text"
      ]
    }
  ],
  "authors": "text",
  "name": "text",
  "description": "text",
  "createdAt": "2026-01-01T00:00:00.000Z",
  "updatedAt": "2026-01-01T00:00:00.000Z"
}
```

### Get workflow tags

name string Required Example: `Production`

```
GET /api/v1/workflows/{workflowId}/tags HTTP/1.1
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

### Update tags of a workflow

id string Read-only Required Example: `2tUt1wbLX592XDdX`

name string Required Example: `Production`

Unsupported media type.

```
PUT /api/v1/workflows/{workflowId}/tags HTTP/1.1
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

### List workflow dependencies

List the credentials, data tables, sub-workflows and error workflow that the workflow uses, and the workflows and agents that use the workflow.

Requires the `workflow:read` API key scope.

The maximum number of items to return.

Default: `100` Example: `100`

Paginate by setting the cursor parameter to the nextCursor attribute returned by the previous request's response. Default value fetches the first "page" of the collection. See pagination for more detail.

```
GET /api/v1/workflows/{workflowId}/dependencies HTTP/1.1
X-N8N-API-KEY: YOUR_API_KEY
Accept: */*

```

```
{
  "data": [
    {
      "type": "agent",
      "id": "2tUt1wbLX592XDdX",
      "name": "Sync customers",
      "projectId": "text"
    }
  ],
  "nextCursor": "text",
  "inaccessibleCount": 1
}
```

### Retrieve the publication status of a workflow

Retrieve the result of the latest publication of a workflow. n8n activates the triggers of a published workflow in the background, so `POST /workflows/{workflowId}/publish` can return before the triggers are active. Use this endpoint to find out if the triggers are active, and which triggers failed. If the instance publishes workflows synchronously, this endpoint returns `404`, and a failed publication returns an error from the publish endpoint.

`in_progress`: n8n is registering the triggers. `published`: all triggers are active. `partial`: some triggers failed. `failed`: the publication failed. The triggers of `liveVersionId` stay active, if any. `not_published`: no version is live.

Possible values: `in_progress` `published` `partial` `failed` `not_published`

ID of the version in the latest publication request. If the request record is gone, the version of the trigger rows. `null` if the workflow was never published, and after an unpublish.

liveVersionId string · nullable Required

ID of the version whose triggers are active. `null` when no trigger is active.

pendingVersionId string · nullable Required

ID of the version that n8n is publishing now. `null` unless `status` is `in_progress`, and `null` while an unpublish is in progress.

errorMessage string · nullable Required

Why the publication failed or is partial. `null` otherwise.

```
GET /api/v1/workflows/{workflowId}/publication-status HTTP/1.1
X-N8N-API-KEY: YOUR_API_KEY
Accept: */*

```

```
{
  "status": "in_progress",
  "versionId": "text",
  "liveVersionId": "text",
  "pendingVersionId": "text",
  "errorMessage": "text",
  "triggers": [
    {
      "nodeId": "text",
      "status": "activated",
      "errorMessage": "text"
    }
  ]
}
```

### Retrieves a specific version of a workflow

Deprecated: use GET /workflows/{workflowId}/versions/{workflowVersionId} instead. Retrieves a specific version of a workflow from workflow history.

Requires the `workflow:read` API key scope.

Example: `{"Jira":{"main":[[{"node":"Jira","type":"main","index":0}]]}}`

```
GET /api/v1/workflows/{workflowId}/{workflowVersionId} HTTP/1.1
X-N8N-API-KEY: YOUR_API_KEY
Accept: */*

```

```
{
  "versionId": "text",
  "workflowId": "text",
  "nodes": [
    {
      "id": "0f5532f9-36ba-4bef-86c7-30d607400b15",
      "name": "Jira",
      "webhookId": "text",
      "disabled": true,
      "notesInFlow": true,
      "notes": "text",
      "type": "n8n-nodes-base.jira",
      "typeVersion": 1,
      "executeOnce": false,
      "alwaysOutputData": false,
      "retryOnFail": false,
      "maxTries": 1,
      "waitBetweenTries": 1,
      "onError": "stopWorkflow",
      "position": [
        -100,
        80
      ],
      "parameters": {
        "ANY_ADDITIONAL_PROPERTY": "anything"
      },
      "credentials": {
        "jiraSoftwareCloudApi": {
          "name": "jiraApi"
        }
      },
      "customTelemetryTags": {
        "tag": [
          {
            "key": "text",
            "value": "text"
          }
        ]
      }
    }
  ],
  "connections": {
    "Jira": {
      "main": [
        [
          {
            "node": "Jira",
            "type": "main",
            "index": 0
          }
        ]
      ]
    }
  },
  "nodeGroups": [
    {
      "id": "9b1c8e2a-4d3f-4a6b-8c7d-1e2f3a4b5c6d",
      "name": "Data processing",
      "description": "Cleans and normalizes incoming records",
      "nodeIds": [
        "text"
      ]
    }
  ],
  "authors": "text",
  "name": "text",
  "description": "text",
  "createdAt": "2026-01-01T00:00:00.000Z",
  "updatedAt": "2026-01-01T00:00:00.000Z"
}
```

Last updated 14 hours ago

© 2026 n8n | All rights reserved