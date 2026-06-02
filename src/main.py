from fastapi import FastAPI
import hello_cxx_ext

app = FastAPI(title="Python-C++ Hello World API")

@app.get("/hello")
def hello(name: str = "World"):
    message = hello_cxx_ext.get_cxx_message(name)
    return {"message": message}
