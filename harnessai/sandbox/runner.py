import os
import signal
import logging
import json
import docker
from fastapi import FastAPI, HTTPException, Request, Response
from pydantic import BaseModel, Field
from opentelemetry import trace
from opentelemetry.sdk.trace import TracerProvider
from opentelemetry.sdk.trace.export import BatchSpanProcessor
from opentelemetry.trace.propagation.tracecontext import TraceContextTextMapPropagator

logging.basicConfig(level=logging.INFO, format='{"time":"%(asctime)s", "level":"%(levelname)s", "message":"%(message)s"}')
logger = logging.getLogger("sandbox-runner")

provider = TracerProvider()
trace.set_tracer_provider(provider)
tracer = trace.get_tracer("sandbox-runner")

app = FastAPI(title="HarnessAI Sandbox Engine")

class ExecutionRequest(BaseModel):
    execution_id: str = Field(..., description="Unique Database Transaction Key Pointer")
    tool: str = Field(..., description="Target runtime tool to call")
    arguments: dict = Field(default_factory=dict, description="Operational parameters for execution")

@app.post("/execute")
async def execute_tool(payload: ExecutionRequest, request: Request):
    carrier = {}
    for key, value in request.headers.items():
        carrier[key] = value

    parent_context = TraceContextTextMapPropagator().extract(carrier=carrier)
      
    with tracer.start_as_current_span("Sandbox.Execute", context=parent_context) as span:
        span.set_attribute("harness.execution_id", payload.execution_id)
        span.set_attribute("harness.tool", payload.tool)
          
        if payload.tool != "execute_command" and payload.tool != "bash":
            logger.error(f"Unsupported operational tool signature profile attempted: {payload.tool}")
            raise HTTPException(status_code=400, detail="Requested execution profile not supported by target runtime environment configuration.")

        command = payload.arguments.get("command")
        if not command:
            raise HTTPException(status_code=400, detail="Execution configuration requires command argument target parameter string input.")

        span.set_attribute("harness.command", command)
        logger.info(f"Initiating container isolation pipeline sequence for execution row reference: {payload.execution_id}")

        try:
            client = docker.from_env()
        except Exception as e:
            logger.error(f"Failed to bind Docker API engine client instance: {str(e)}")
            raise HTTPException(status_code=500, detail="Infrastructure execution platform error binding daemon dependencies.")

        container = None
        try:
            container = client.containers.create(
                image="alpine:3.19",
                command=["sh", "-c", command],
                network_mode="none", # Strict isolation
                mem_limit="128m", # Limit container to 128MB of memory
                nano_cpus=500000000, # Hard constraint matching exactly 0.5 Cores processing capacity
                user="nobody", # Run as unprivileged user
                read_only=True, # Read-only root filesystem
                security_opt=["no-new-privileges:true"] # Prevent privilege escalation
            )

            container.start()

            # Execute run loop matching exact max 5s timeout budget constraint
            try:
                result = container.wait(timeout=5.0)
                exit_code = result.get("StatusCode", -1)
            except Exception as wait_err:
                logger.warn(f"Container runtime execution exceeded limits threshold for transaction: {payload.execution_id}")
                try:
                    container.kill()
                except Exception:
                    pass
                exit_code = -124  # SIGALRM timeout code mapping representation
                stdout = ""
                stderr = "Process execution budget limit breached. Forcefully terminated container environment operations after 5.0s."
                  
                span.set_attribute("harness.execution_timeout", True)
                span.set_attribute("harness.exit_code", exit_code)
                  
                return {
                    "stdout": stdout,
                    "stderr": stderr,
                    "exit_code": exit_code
                }

            stdout = container.logs(stdout=True, stderr=False).decode("utf-8", errors="replace")
            stderr = container.logs(stdout=False, stderr=True).decode("utf-8", errors="replace")

            span.set_attribute("harness.exit_code", exit_code)
              
            return {
                "stdout": stdout,
                "stderr": stderr,
                "exit_code": exit_code
            }

        except Exception as container_err:
            logger.error(f"Failed process processing block during Docker runtime execution pipeline: {str(container_err)}")
            raise HTTPException(status_code=500, detail=f"Runtime environment mapping failure: {str(container_err)}")

        finally:
            if container:
                try:
                    container.remove(force=True)
                except Exception as cleanup_err:
                    logger.error(f"Resource cleanup failure for execution context {payload.execution_id}: {str(cleanup_err)}")
