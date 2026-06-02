# Codebase Architecture - HarnessAI Application Suite

This document provides a comprehensive mapping of the directory structure, component configurations, telemetry schemas, and request-response pathways for the workspace.

---

## 1. Directory Structure

Below is the complete tree layout of the workspace, displaying both the Python/C++ template and the full HarnessAI Governance Gateway system:

```
/home/norman2/2-6-26-ai-harness
├── pyproject.toml                         # Python package specification and pytest config
├── setup.py                               # Setuptools extension build configuration for C++
├── Dockerfile                             # Multi-stage Docker deployment definition (hello-world API)
├── docker-compose.yml                     # Docker Compose file for local service testing
├── README.md                              # Main deployment and testing documentation
├── PROMPT1.md                             # Specification prompt defining the hello-world requirements
├── HarnessAI Gateway Architecture Design.md # Design specification document
├── codebase-architecture.md               # [THIS FILE] Architecture mapping
├── k8s/                                   # Kubernetes orchestration manifests (hello-world API)
│   ├── deployment.yaml                    # Deployment descriptor for the FastAPI container
│   └── service.yaml                       # NodePort service descriptor exposing the app
├── src/                                   # hello-world API source code
│   ├── main.py                            # FastAPI application serving HTTP endpoints
│   └── cxx_extension/                     # C++ backend extension code
│       ├── hello.cpp                      # C++ implementation file
│       └── bindings.cpp                   # pybind11 module bindings definition
├── tests/                                 # hello-world automated test suites
│   ├── test_api.py                        # FastAPI integration and endpoint tests
│   └── test_cxx.py                        # Direct C++ extension unit tests
└── harnessai/                             # [NEW] HarnessAI Governance Gateway implementation
    ├── go.mod                             # Go package dependencies manifest
    ├── go.sum                             # Go package dependency check hashes
    ├── cmd/                               # Command binaries
    │   └── gateway/                       # Go interceptor gateway server
    │       └── main.go                    # Gateway entrypoint & manual approvals API
    ├── db/                                # Database layer
    │   └── migrations/                    # SQL schema migrations
    │       └── 000001_create_agent_states.up.sql  # postgres schema configuration
    ├── pkg/                               # Shared Go library packages
    │   ├── evaluator/                     # Scanning and safety verification pipeline
    │   │   └── evaluator.go               # command blacklist & domain whitelist checks
    │   ├── gateway/                       # JSON-RPC tool proxy interception logic
    │   │   └── handler.go                 # JSON-RPC parser, evaluator exec, approval blocking
    │   ├── state/                         # State persistence engine
    │   │   └── db.go                      # postgres operations, transactions, and locking
    │   └── telemetry/                     # Distributed transaction tracing
    │       └── otel.go                    # OpenTelemetry instrumentation initialization
    └── sandbox/                           # Command isolation sandbox container runner
        ├── Dockerfile                     # Python 3.11 builder configuration
        ├── requirements.txt               # sandbox python dependencies
        ├── app.py                         # initialization module helper
        └── runner.py                      # FastAPI microservice wrapper spawning docker containers
```

---

## 2. Component Diagram & Interception Flow

The following diagram details the flow of JSON-RPC tool calls from an autonomous agent being intercepted, scanned, persisted, approved, and executed inside a strict sandbox container:

```mermaid
graph TD
    Agent[Agent Runtime] -->|JSON-RPC 2.0 Request tools/call| GoGateway[HarnessAI Core Proxy <br> cmd/gateway/main.go]
    
    subgraph Go Interceptor Gateway
        GoGateway -->|1. Parse & Extract Context| Handler[Proxy Handler <br> pkg/gateway/handler.go]
        Handler -->|2. Log baseline execution state: RECEIVED| DB[Postgres Client <br> pkg/state/db.go]
        DB -->|Query/Insert| PostgresDB[(PostgreSQL Store)]
        Handler -->|3. Run Policies: EVALUATING| Eval[Evaluator Engine <br> pkg/evaluator/evaluator.go]
        Eval -->|Command Blacklist / Domain Whitelist| Eval
        Handler -->|4. If Risk Flagged: PENDING_APPROVAL| AppQueue[Human manual approval gate channel]
        Admin[Administrator / HITL] -->|POST /api/v1/harness/approve/ID| GoGateway
        GoGateway -->|Resolve state: APPROVED| AppQueue
        Handler -->|5. Forward payload: EXECUTING| Sandbox[Sandbox Client]
    end

    subgraph Isolated Sandbox Runner Container
        Sandbox -->|HTTP POST /execute| PyRunner[Sandbox FastAPI Service <br> sandbox/runner.py]
        PyRunner -->|6. docker run --privileged| DockerDaemon[Host Docker Daemon]
        DockerDaemon -->|7. Spawns ephemeral container| TargetCont[Alpine Linux Container]
        TargetCont -->|Hard limits: 128MB RAM, 0.5 CPU, no network, max 5s timeout| SubProcess[Command Execution]
        SubProcess -->|Returns stdout/stderr/exit_code| PyRunner
        PyRunner -->|Returns payload| Handler
    end

    Handler -->|8. Persist results: COMPLETED| DB
    Handler -->|9. Output JSON-RPC result| Agent
```

---

## 3. Tech Stack Specs (HarnessAI Gateway)

| Component | Technical Details | Role |
| :--- | :--- | :--- |
| **Go Core Interceptor** | Go 1.22/1.25, `net/http` | Intercepts HTTP JSON-RPC payloads, manages concurrent transaction execution, registers trace contexts, and routes requests downstream. |
| **State persistence engine** | PostgreSQL, connection pool (`25 max open`), atomic transaction wrapper | Tracks execution status (`RECEIVED`, `EVALUATING`, `PENDING_APPROVAL`, `APPROVED`, `EXECUTING`, `COMPLETED`, `REJECTED`), utilizing row-level locks (`SELECT ... FOR UPDATE`) to block race conditions. |
| **Distributed Telemetry** | OpenTelemetry gRPC OTLP client exporter | Traces agent decisions by mapping heuristics trace contexts (`traceparent`) across proxy and sandbox boundaries. |
| **Isolation sandbox runner** | Python 3.11 slim, FastAPI, `docker-py` | Binds to Docker engine socket. Spawns transient node containers (e.g. `alpine:3.19`) with resource boundaries: `mem_limit="128m"`, `nano_cpus=500000000` (0.5 cores), `read_only=True`, `network_mode="none"`, running under unprivileged user `nobody`, enforcing a hard `5.0s` timeout limit. |
