cmake_minimum_required(VERSION 3.5.0)
project(unic)
add_library(unic_engine SHARED IMPORTED)
set_target_properties(unic_engine PROPERTIES
    IMPORTED_LOCATION "${CMAKE_CURRENT_SOURCE_DIR}/../../../libs/${OHOS_ARCH}/libunic_engine.so")
add_library(unic SHARED bridge.cpp)
target_compile_features(unic PRIVATE cxx_std_17)
target_link_libraries(unic PUBLIC libace_napi.z.so unic_engine)
