cmake_minimum_required(VERSION 3.24)

project(OpenComputerUseNativeWindows LANGUAGES CXX)

if(NOT WIN32)
    message(FATAL_ERROR "OpenComputerUseNativeWindows only supports Windows.")
endif()

set(CMAKE_CXX_STANDARD 20)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_CXX_EXTENSIONS OFF)

if(NOT CMAKE_BUILD_TYPE AND NOT CMAKE_CONFIGURATION_TYPES)
    set(CMAKE_BUILD_TYPE Release CACHE STRING "Build type" FORCE)
endif()

set(OCU_HELPER_SOURCES
    src/main.cpp
    src/ipc/frame.cpp
    src/ipc/json.cpp
    src/ipc/pipe.cpp
    src/ipc/control_server.cpp
    src/win/win_util.cpp
    src/media/sample_queue.cpp
    src/media/convert.cpp
    src/media/mf_encoder.cpp
    src/media/media_session.cpp
    src/media/image_tap.cpp
)

add_executable(ocu-native-helper ${OCU_HELPER_SOURCES})

target_include_directories(ocu-native-helper PRIVATE src)

target_compile_definitions(ocu-native-helper PRIVATE
    UNICODE
    _UNICODE
    WIN32_LEAN_AND_MEAN
    NOMINMAX
    _WIN32_WINNT=0x0A00
    WINVER=0x0A00
)

target_compile_options(ocu-native-helper PRIVATE
    /W4
    /permissive-
    /utf-8
    /EHsc
    /Zc:__cplusplus
    /MP
)

# Static CRT (/MT for Release, /MTd for Debug) so the helper has no VC runtime DLL dependency.
set_property(TARGET ocu-native-helper PROPERTY MSVC_RUNTIME_LIBRARY "MultiThreaded$<$<CONFIG:Debug>:Debug>")

target_link_libraries(ocu-native-helper PRIVATE
    windowsapp
    d3d11
    dxgi
    mf
    mfplat
    mfuuid
    windowscodecs
    ole32
    user32
    advapi32
    runtimeobject
)

option(OCU_BUILD_SYNTHETIC_TESTS "Build synthetic (non-desktop) helper unit tests" ON)
if(OCU_BUILD_SYNTHETIC_TESTS)
    add_executable(ocu-native-helper-tests EXCLUDE_FROM_ALL
        tests/synthetic_tests.cpp
        src/ipc/frame.cpp
        src/ipc/json.cpp
        src/media/sample_queue.cpp
        src/media/convert.cpp
        src/media/image_tap.cpp
    )
    target_include_directories(ocu-native-helper-tests PRIVATE src)
    target_compile_definitions(ocu-native-helper-tests PRIVATE
        UNICODE _UNICODE WIN32_LEAN_AND_MEAN NOMINMAX _WIN32_WINNT=0x0A00 WINVER=0x0A00
    )
    target_compile_options(ocu-native-helper-tests PRIVATE
        /W4 /permissive- /utf-8 /EHsc /Zc:__cplusplus /MP
    )
    target_link_libraries(ocu-native-helper-tests PRIVATE
        windowscodecs
        ole32
    )
    set_property(TARGET ocu-native-helper-tests PROPERTY MSVC_RUNTIME_LIBRARY "MultiThreaded$<$<CONFIG:Debug>:Debug>")
endif()
