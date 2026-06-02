import hello_cxx_ext

def test_cxx_message():
    res = hello_cxx_ext.get_cxx_message("Alice")
    assert res == "Hello, Alice from C++!"
