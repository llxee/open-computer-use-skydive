#pragma once

#include <cstdint>
#include <string>
#include <string_view>
#include <utility>
#include <vector>

namespace ocu::json {

enum class Type { Null, Bool, Int, String, Array, Object };

// Minimal strict JSON value used for the helper control channel.
// Only integers in the JSON safe range (-(2^53-1) .. 2^53-1) are accepted.
class Value {
public:
    Value() = default;

    static Value MakeNull();
    static Value MakeBool(bool v);
    static Value MakeInt(int64_t v);
    static Value MakeString(std::string v);
    static Value MakeArray();
    static Value MakeObject();

    Type type() const { return type_; }
    bool isNull() const { return type_ == Type::Null; }
    bool isBool() const { return type_ == Type::Bool; }
    bool isInt() const { return type_ == Type::Int; }
    bool isString() const { return type_ == Type::String; }
    bool isArray() const { return type_ == Type::Array; }
    bool isObject() const { return type_ == Type::Object; }

    bool asBool() const { return bool_; }
    int64_t asInt() const { return int_; }
    const std::string& asString() const { return str_; }
    const std::vector<Value>& items() const { return arr_; }
    const std::vector<std::pair<std::string, Value>>& members() const { return obj_; }

    const Value* Find(std::string_view key) const;
    Value* FindMutable(std::string_view key);
    void Set(std::string key, Value value);
    void Push(Value value);

private:
    Type type_ = Type::Null;
    bool bool_ = false;
    int64_t int_ = 0;
    std::string str_;
    std::vector<Value> arr_;
    std::vector<std::pair<std::string, Value>> obj_;
};

inline constexpr int64_t kMaxSafeInteger = 9007199254740991LL;  // 2^53 - 1

bool IsValidUtf8(std::string_view text);

// Strict UTF-8 JSON parser. Rejects BOM, invalid UTF-8, lone surrogates,
// duplicate object keys, non-integer numbers, and trailing non-whitespace.
bool ParseStrict(std::string_view text, Value& out, std::string& err);

std::string Escape(std::string_view text);
std::string Dump(const Value& value);

}  // namespace ocu::json
