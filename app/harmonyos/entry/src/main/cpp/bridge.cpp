#include <cstdlib>
#include <memory>
#include <string>
#include <napi/native_api.h>
#include "generated/libunic_engine.h"

namespace {
struct Call {
    napi_async_work work{};
    napi_deferred deferred{};
    std::string method;
    std::string body;
    char *result{};

    ~Call() { std::free(result); }
};

bool Read(napi_env env, napi_value arg, std::string &dest)
{
    size_t length{};
    if (napi_get_value_string_utf8(env, arg, nullptr, 0, &length) != napi_ok) {
        return false;
    }
    dest.resize(length);
    return napi_get_value_string_utf8(env, arg, dest.data(), length + 1, &length) == napi_ok;
}

void Execute(napi_env, void *data)
{
    auto &call = *static_cast<Call *>(data);
    call.result = UnicRequest(call.method.data(), call.body.data());
}

void Complete(napi_env env, napi_status status, void *data)
{
    std::unique_ptr<Call> call(static_cast<Call *>(data));
    napi_value result;
    if (status == napi_ok && call->result &&
        napi_create_string_utf8(env, call->result, NAPI_AUTO_LENGTH, &result) == napi_ok) {
        napi_resolve_deferred(env, call->deferred, result);
    } else {
        napi_get_undefined(env, &result);
        napi_reject_deferred(env, call->deferred, result);
    }
    napi_delete_async_work(env, call->work);
}

napi_value Request(napi_env env, napi_callback_info info)
{
    auto call = std::make_unique<Call>();
    size_t count = 2;
    napi_value args[2], label, promise;
    if (napi_get_cb_info(env, info, &count, args, nullptr, nullptr) != napi_ok || count != 2 ||
        !Read(env, args[0], call->method) || !Read(env, args[1], call->body)) {
        napi_throw_type_error(env, nullptr, "Invalid request");
        return nullptr;
    }
    if (napi_create_promise(env, &call->deferred, &promise) != napi_ok ||
        napi_create_string_utf8(env, "Unic", NAPI_AUTO_LENGTH, &label) != napi_ok ||
        napi_create_async_work(env, nullptr, label, Execute, Complete, call.get(), &call->work) != napi_ok ||
        napi_queue_async_work(env, call->work) != napi_ok) {
        if (call->work) napi_delete_async_work(env, call->work);
        napi_throw_error(env, nullptr, "Engine unavailable");
        return nullptr;
    }
    call.release();
    return promise;
}

napi_value Init(napi_env env, napi_value exports)
{
    napi_property_descriptor method = {"request", nullptr, Request, nullptr, nullptr, nullptr, napi_default, nullptr};
    napi_define_properties(env, exports, 1, &method);
    return exports;
}

napi_module module = {1, 0, nullptr, Init, "unic", nullptr, {nullptr}};
}

extern "C" __attribute__((constructor)) void RegisterUnic() { napi_module_register(&module); }
