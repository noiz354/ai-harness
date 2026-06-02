# Python-C++ FastAPI Hello World Application

This project builds a hybrid Python 3.11/C++ web application. The C++ code is bound to Python using `pybind11` and served via a FastAPI REST API. The project uses `uv` for package management, and can be run locally, via Docker Compose, or deployed using Minikube inside Docker.

## Project Structure

```
.
├── pyproject.toml
├── setup.py
├── Dockerfile
├── docker-compose.yml
├── k8s/
│   ├── deployment.yaml
│   └── service.yaml
├── src/
│   ├── main.py (FastAPI application)
│   └── cxx_extension/
│       ├── hello.cpp (C++ extension source)
│       └── bindings.cpp (pybind11 module bindings)
└── tests/
    ├── test_cxx.py (C++ unit tests)
    └── test_api.py (API endpoint tests)
```

---

## 1. Local Development and Testing (using `uv`)

To compile the C++ extension and run tests locally, follow these steps:

### Setup and Build

1. Create a Python 3.11 virtual environment:
   ```bash
   uv venv --python 3.11
   ```

2. Activate the environment:
   ```bash
   source .venv/bin/activate
   ```

3. Install the package in editable mode along with its test dependencies:
   ```bash
   uv pip install -e ".[test]"
   ```

### Run Tests

Run the test suite using `pytest`:
```bash
uv run pytest
```

### Run the FastAPI App

Start the development server:
```bash
uv run uvicorn src.main:app --reload --host 127.0.0.1 --port 8000
```
Visit `http://127.0.0.1:8000/hello?name=World` to test.

---

## 2. Docker Compose Deployment

Build and run the application inside a multi-stage Docker container using Docker Compose:

1. Build and run the services:
   ```bash
   docker-compose up --build -d
   ```

2. Test the API:
   ```bash
   curl "http://localhost:8000/hello?name=DockerCompose"
   ```

3. Stop the services:
   ```bash
   docker-compose down
   ```

---

## 3. Kubernetes Setup (Minikube inside Docker)

To run the application inside Kubernetes using Minikube with the Docker driver:

1. Start Minikube inside Docker:
   ```bash
   minikube start --driver=docker
   ```

2. Configure your shell's Docker environment to point to Minikube's Docker daemon:
   ```bash
   eval $(minikube -p minikube docker-env)
   ```

3. Build the container image directly into Minikube's Docker environment:
   ```bash
   docker build -t hello-cxx-app:latest .
   ```

4. Apply the Kubernetes manifests:
   ```bash
   kubectl apply -f k8s/
   ```

5. Access the application:
   - To find the service URL:
     ```bash
     minikube service hello-cxx-service --url
     ```
   - Request the `/hello` endpoint:
     ```bash
     curl "$(minikube service hello-cxx-service --url)/hello?name=Minikube"
     ```

---

## 4. HarnessAI Governance Gateway Integration (Minikube Deployment)

To build and run the HarnessAI Governance Gateway stack (Postgres DB, Go Interceptor Gateway, and Python Sandbox Runner) in Minikube:

### Build and Setup

1. Configure your shell's Docker environment to point to Minikube's Docker daemon:
   ```bash
   eval $(minikube -p minikube docker-env)
   ```

2. Build the HarnessAI images:
   ```bash
   # Build Sandbox runner image
   docker build -t harnessai-sandbox:latest -f harnessai/sandbox/Dockerfile harnessai/sandbox

   # Build Go Proxy Gateway image
   docker build -t harnessai-gateway:latest -f harnessai/Dockerfile harnessai
   ```

3. Cache the baseline isolated execution environment container:
   ```bash
   docker pull alpine:3.19
   ```

4. Apply the Kubernetes manifests:
   ```bash
   kubectl apply -f k8s/harnessai-db.yaml
   kubectl apply -f k8s/harnessai-sandbox.yaml
   kubectl apply -f k8s/harnessai-gateway.yaml
   ```

5. Confirm all pods are running successfully:
   ```bash
   kubectl get pods
   ```

### Verification and Manual Approval Flow

1. Set up a secure port-forward to map `localhost:30090` to the gateway container's port:
   ```bash
   kubectl port-forward service/harnessai-gateway-service 30090:8000 --address 127.0.0.1
   ```

2. Verify DB schema auto-initialization:
   ```bash
   kubectl exec deploy/harnessai-db -- psql -U postgres -d harnessai -c "\dt"
   kubectl exec deploy/harnessai-db -- psql -U postgres -d harnessai -c "\dT"
   ```

3. Test benign command execution (passes evaluation automatically):
   ```bash
   curl -s -X POST -H "Content-Type: application/json" \
     -d '{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": {"name": "execute_command", "arguments": {"command": "echo '\''Hello from Minikube!'\''"}}}' \
     http://127.0.0.1:30090/api/v1/harness/intercept
   ```
   **Expected Response:** `{"stdout":"Hello from Minikube!\n","stderr":"","exit_code":0}`

4. Test unsafe command blocking (triggers evaluation warning and pauses):
   ```bash
   curl -s -X POST -H "Content-Type: application/json" \
     -d '{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": {"name": "execute_command", "arguments": {"command": "rm -rf /tmp/testing"}}}' \
     http://127.0.0.1:30090/api/v1/harness/intercept
   ```
   *(This request will block, waiting for manual approval.)*

5. In another terminal window, list the execution records to locate the `PENDING_APPROVAL` ID:
   ```bash
   kubectl exec deploy/harnessai-db -- psql -U postgres -d harnessai -c "select id, state, tool_name, arguments from agent_executions;"
   ```

6. Send the human approval POST request to release the execution:
   ```bash
   curl -s -X POST -H "Content-Type: application/json" -d '{"approved": true}' \
     http://127.0.0.1:30090/api/v1/harness/approve/<EXECUTION_ID>
   ```
   *(The blocked intercept curl command will unblock, run in the sandbox, and output result exit code 0.)*
