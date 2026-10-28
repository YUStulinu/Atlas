# Atlas engine: walking routes on OpenStreetMap (contraction hierarchies) and the itinerary solver.
#   cmake -S engine -B engine/build && cmake --build engine/build --config Release
cmake_minimum_required(VERSION 3.22)
project(atlas_engine CXX)

set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
if(NOT CMAKE_BUILD_TYPE AND NOT CMAKE_CONFIGURATION_TYPES)
  set(CMAKE_BUILD_TYPE Release)
endif()
if(MSVC)
  add_compile_options(/utf-8 /W3 /permissive-)
else()
  add_compile_options(-Wall -Wextra)
endif()

set(ATLAS_THIRD_PARTY "${CMAKE_CURRENT_SOURCE_DIR}/../third_party" CACHE PATH "nlohmann/json.hpp lives here")

add_library(atlas_core STATIC src/graph.cpp src/ch.cpp src/hours.cpp src/city.cpp src/solver.cpp src/plan.cpp src/bench.cpp)
target_include_directories(atlas_core PUBLIC src "${ATLAS_THIRD_PARTY}")

add_executable(atlas-engine src/main.cpp)
target_link_libraries(atlas-engine PRIVATE atlas_core)

enable_testing()
add_executable(engine_tests tests/engine_tests.cpp)
target_link_libraries(engine_tests PRIVATE atlas_core)
add_test(NAME engine_tests COMMAND engine_tests)
