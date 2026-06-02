from fastapi.testclient import TestClient
from src.main import app

client = TestClient(app)

def test_hello_endpoint():
    response = client.get("/hello?name=Bob")
    assert response.status_code == 200
    assert response.json() == {"message": "Hello, Bob from C++!"}

def test_hello_endpoint_default():
    response = client.get("/hello")
    assert response.status_code == 200
    assert response.json() == {"message": "Hello, World from C++!"}
