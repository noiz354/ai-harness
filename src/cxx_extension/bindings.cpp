#include <pybind11/pybind11.h>
#include <string>

namespace py = pybind11;

std::string get_cxx_message(const std::string& name);

PYBIND11_MODULE(hello_cxx_ext, m) {
    m.doc() = "C++ extension helper module";
    m.def("get_cxx_message", &get_cxx_message, "A function that returns hello world message", py::arg("name"));
}
