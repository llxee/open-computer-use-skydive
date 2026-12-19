#include "ipc/json.h"

#include <algorithm>
#include <cstdio>
#include <limits>

namespace ocu::json {

namespace {

constexpr int kMaxDepth = 32;

bool IsContinuationByte(unsigned char c) { return (c & 0xC0) == 0x80; }

// Validates one UTF-8 scalar at text[pos], advancing pos. Rejects overlong
// encodings, UTF-8 encoded surrogates, values > U+10FFFF, and truncated input.
bool DecodeUtf8Scalar(std::string_view text, size_t& pos, uint32_t& cp) {
    if (pos >= text.size()) return false;
    const unsigned char b0 = static_cast<unsigned char>(text[pos]);
    if (b0 < 0x80) {
        cp = b0;
        ++pos;
        return true;
    }
    size_t need = 0;
    uint32_t value = 0;
    uint32_t minValue = 0;
    if ((b0 & 0xE0) == 0xC0) {
        need = 2;
        value = b0 & 0x1F;
        minValue = 0x80;
    } else if ((b0 & 0xF0) == 0xE0) {
        need = 3;
        value = b0 & 0x0F;
        minValue = 0x800;
    } else if ((b0 & 0xF8) == 0xF0) {
        need = 4;
        value = b0 & 0x07;
        minValue = 0x10000;
    } else {
        return false;
    }
    if (pos + need > text.size()) return false;
    for (size_t i = 1; i < need; ++i) {
        const unsigned char b = static_cast<unsigned char>(text[pos + i]);
        if (!IsContinuationByte(b)) return false;
        value = (value << 6) | (b & 0x3F);
    }
    if (value < minValue) return false;
    if (value > 0x10FFFF) return false;
    if (value >= 0xD800 && value <= 0xDFFF) return false;
    cp = value;
    pos += need;
    return true;
}

void AppendUtf8(std::string& out, uint32_t cp) {
    if (cp <= 0x7F) {
        out.push_back(static_cast<char>(cp));
    } else if (cp <= 0x7FF) {
        out.push_back(static_cast<char>(0xC0 | (cp >> 6)));
        out.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
    } else if (cp <= 0xFFFF) {
        out.push_back(static_cast<char>(0xE0 | (cp >> 12)));
        out.push_back(static_cast<char>(0x80 | ((cp >> 6) & 0x3F)));
        out.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
    } else {
        out.push_back(static_cast<char>(0xF0 | (cp >> 18)));
        out.push_back(static_cast<char>(0x80 | ((cp >> 12) & 0x3F)));
        out.push_back(static_cast<char>(0x80 | ((cp >> 6) & 0x3F)));
        out.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
    }
}

class Parser {
public:
    explicit Parser(std::string_view text) : text_(text) {}

    bool Parse(Value& out, std::string& err) {
        SkipWs();
        if (!ParseValue(out, 0, err)) return false;
        SkipWs();
        if (pos_ != text_.size()) {
            err = "trailing content after JSON value";
            return false;
        }
        return true;
    }

private:
    void SkipWs() {
        while (pos_ < text_.size()) {
            const char c = text_[pos_];
            if (c == ' ' || c == '\t' || c == '\n' || c == '\r') {
                ++pos_;
            } else {
                break;
            }
        }
    }

    bool Fail(std::string& err, const char* message) {
        err = message;
        return false;
    }

    bool ParseValue(Value& out, int depth, std::string& err) {
        if (depth > kMaxDepth) return Fail(err, "JSON nesting too deep");
        if (pos_ >= text_.size()) return Fail(err, "unexpected end of JSON");
        const char c = text_[pos_];
        switch (c) {
            case '{': return ParseObject(out, depth, err);
            case '[': return ParseArray(out, depth, err);
            case '"': {
                std::string s;
                if (!ParseString(s, err)) return false;
                out = Value::MakeString(std::move(s));
                return true;
            }
            case 't':
                if (text_.substr(pos_, 4) == "true") {
                    pos_ += 4;
                    out = Value::MakeBool(true);
                    return true;
                }
                return Fail(err, "invalid literal");
            case 'f':
                if (text_.substr(pos_, 5) == "false") {
                    pos_ += 5;
                    out = Value::MakeBool(false);
                    return true;
                }
                return Fail(err, "invalid literal");
            case 'n':
                if (text_.substr(pos_, 4) == "null") {
                    pos_ += 4;
                    out = Value::MakeNull();
                    return true;
                }
                return Fail(err, "invalid literal");
            default:
                if (c == '-' || (c >= '0' && c <= '9')) return ParseInteger(out, err);
                return Fail(err, "unexpected character in JSON");
        }
    }

    bool ParseInteger(Value& out, std::string& err) {
        const size_t start = pos_;
        bool negative = false;
        if (pos_ < text_.size() && text_[pos_] == '-') {
            negative = true;
            ++pos_;
        }
        if (pos_ >= text_.size() || text_[pos_] < '0' || text_[pos_] > '9') {
            return Fail(err, "invalid number");
        }
        const size_t digitsStart = pos_;
        if (text_[pos_] == '0') {
            ++pos_;
            if (pos_ < text_.size() && text_[pos_] >= '0' && text_[pos_] <= '9') {
                return Fail(err, "leading zero in number");
            }
        } else {
            while (pos_ < text_.size() && text_[pos_] >= '0' && text_[pos_] <= '9') ++pos_;
        }
        if (pos_ < text_.size()) {
            const char next = text_[pos_];
            if (next == '.' || next == 'e' || next == 'E' || next == '+' || next == '-') {
                return Fail(err, "only integer JSON numbers are supported");
            }
        }
        const std::string_view digits = text_.substr(digitsStart, pos_ - digitsStart);
        if (digits.size() > 16) return Fail(err, "integer out of range");
        int64_t value = 0;
        for (char ch : digits) {
            value = value * 10 + (ch - '0');
            if (value > kMaxSafeInteger) return Fail(err, "integer out of range");
        }
        if (negative) value = -value;
        if (pos_ == start) return Fail(err, "invalid number");
        out = Value::MakeInt(value);
        return true;
    }

    bool ParseHex4(uint32_t& out, std::string& err) {
        if (pos_ + 4 > text_.size()) return Fail(err, "truncated \\u escape");
        uint32_t v = 0;
        for (int i = 0; i < 4; ++i) {
            const char c = text_[pos_ + i];
            v <<= 4;
            if (c >= '0' && c <= '9') {
                v |= static_cast<uint32_t>(c - '0');
            } else if (c >= 'a' && c <= 'f') {
                v |= static_cast<uint32_t>(c - 'a' + 10);
            } else if (c >= 'A' && c <= 'F') {
                v |= static_cast<uint32_t>(c - 'A' + 10);
            } else {
                return Fail(err, "invalid hex digit in \\u escape");
            }
        }
        pos_ += 4;
        out = v;
        return true;
    }

    bool ParseString(std::string& out, std::string& err) {
        if (pos_ >= text_.size() || text_[pos_] != '"') return Fail(err, "expected string");
        ++pos_;
        out.clear();
        while (pos_ < text_.size()) {
            const unsigned char c = static_cast<unsigned char>(text_[pos_]);
            if (c == '"') {
                ++pos_;
                return true;
            }
            if (c < 0x20) return Fail(err, "unescaped control character in string");
            if (c == '\\') {
                ++pos_;
                if (pos_ >= text_.size()) return Fail(err, "truncated escape");
                const char e = text_[pos_++];
                switch (e) {
                    case '"': out.push_back('"'); break;
                    case '\\': out.push_back('\\'); break;
                    case '/': out.push_back('/'); break;
                    case 'b': out.push_back('\b'); break;
                    case 'f': out.push_back('\f'); break;
                    case 'n': out.push_back('\n'); break;
                    case 'r': out.push_back('\r'); break;
                    case 't': out.push_back('\t'); break;
                    case 'u': {
                        uint32_t cp = 0;
                        if (!ParseHex4(cp, err)) return false;
                        if (cp >= 0xD800 && cp <= 0xDBFF) {
                            if (pos_ + 1 >= text_.size() || text_[pos_] != '\\' || text_[pos_ + 1] != 'u') {
                                return Fail(err, "lone high surrogate");
                            }
                            pos_ += 2;
                            uint32_t low = 0;
                            if (!ParseHex4(low, err)) return false;
                            if (low < 0xDC00 || low > 0xDFFF) return Fail(err, "invalid low surrogate");
                            cp = 0x10000 + ((cp - 0xD800) << 10) + (low - 0xDC00);
                        } else if (cp >= 0xDC00 && cp <= 0xDFFF) {
                            return Fail(err, "lone low surrogate");
                        }
                        AppendUtf8(out, cp);
                        break;
                    }
                    default:
                        return Fail(err, "invalid escape sequence");
                }
                continue;
            }
            if (c < 0x80) {
                out.push_back(static_cast<char>(c));
                ++pos_;
            } else {
                uint32_t cp = 0;
                if (!DecodeUtf8Scalar(text_, pos_, cp)) return Fail(err, "invalid UTF-8 in string");
                out.push_back(static_cast<char>(c));
                // Append remaining bytes of the already-validated sequence.
                if (cp <= 0x7FF) {
                    out.push_back(text_[pos_ - 1]);
                } else if (cp <= 0xFFFF) {
                    out.push_back(text_[pos_ - 2]);
                    out.push_back(text_[pos_ - 1]);
                } else {
                    out.push_back(text_[pos_ - 3]);
                    out.push_back(text_[pos_ - 2]);
                    out.push_back(text_[pos_ - 1]);
                }
            }
        }
        return Fail(err, "unterminated string");
    }

    bool ParseArray(Value& out, int depth, std::string& err) {
        ++pos_;  // '['
        out = Value::MakeArray();
        SkipWs();
        if (pos_ < text_.size() && text_[pos_] == ']') {
            ++pos_;
            return true;
        }
        for (;;) {
            SkipWs();
            Value item;
            if (!ParseValue(item, depth + 1, err)) return false;
            out.Push(std::move(item));
            SkipWs();
            if (pos_ >= text_.size()) return Fail(err, "unterminated array");
            if (text_[pos_] == ',') {
                ++pos_;
                continue;
            }
            if (text_[pos_] == ']') {
                ++pos_;
                return true;
            }
            return Fail(err, "expected ',' or ']' in array");
        }
    }

    bool ParseObject(Value& out, int depth, std::string& err) {
        ++pos_;  // '{'
        out = Value::MakeObject();
        SkipWs();
        if (pos_ < text_.size() && text_[pos_] == '}') {
            ++pos_;
            return true;
        }
        for (;;) {
            SkipWs();
            if (pos_ >= text_.size() || text_[pos_] != '"') return Fail(err, "expected object key string");
            std::string key;
            if (!ParseString(key, err)) return false;
            if (out.Find(key) != nullptr) return Fail(err, "duplicate object key");
            SkipWs();
            if (pos_ >= text_.size() || text_[pos_] != ':') return Fail(err, "expected ':' after object key");
            ++pos_;
            SkipWs();
            Value value;
            if (!ParseValue(value, depth + 1, err)) return false;
            out.Set(std::move(key), std::move(value));
            SkipWs();
            if (pos_ >= text_.size()) return Fail(err, "unterminated object");
            if (text_[pos_] == ',') {
                ++pos_;
                continue;
            }
            if (text_[pos_] == '}') {
                ++pos_;
                return true;
            }
            return Fail(err, "expected ',' or '}' in object");
        }
    }

    std::string_view text_;
    size_t pos_ = 0;
};

void DumpValue(const Value& v, std::string& out) {
    switch (v.type()) {
        case Type::Null:
            out += "null";
            break;
        case Type::Bool:
            out += v.asBool() ? "true" : "false";
            break;
        case Type::Int:
            out += std::to_string(v.asInt());
            break;
        case Type::String:
            out.push_back('"');
            out += Escape(v.asString());
            out.push_back('"');
            break;
        case Type::Array: {
            out.push_back('[');
            bool first = true;
            for (const auto& item : v.items()) {
                if (!first) out.push_back(',');
                first = false;
                DumpValue(item, out);
            }
            out.push_back(']');
            break;
        }
        case Type::Object: {
            out.push_back('{');
            bool first = true;
            for (const auto& kv : v.members()) {
                if (!first) out.push_back(',');
                first = false;
                out.push_back('"');
                out += Escape(kv.first);
                out += "\":";
                DumpValue(kv.second, out);
            }
            out.push_back('}');
            break;
        }
    }
}

}  // namespace

Value Value::MakeNull() { return Value(); }

Value Value::MakeBool(bool v) {
    Value out;
    out.type_ = Type::Bool;
    out.bool_ = v;
    return out;
}

Value Value::MakeInt(int64_t v) {
    Value out;
    out.type_ = Type::Int;
    out.int_ = v;
    return out;
}

Value Value::MakeString(std::string v) {
    Value out;
    out.type_ = Type::String;
    out.str_ = std::move(v);
    return out;
}

Value Value::MakeArray() {
    Value out;
    out.type_ = Type::Array;
    return out;
}

Value Value::MakeObject() {
    Value out;
    out.type_ = Type::Object;
    return out;
}

const Value* Value::Find(std::string_view key) const {
    for (const auto& kv : obj_) {
        if (kv.first == key) return &kv.second;
    }
    return nullptr;
}

Value* Value::FindMutable(std::string_view key) {
    for (auto& kv : obj_) {
        if (kv.first == key) return &kv.second;
    }
    return nullptr;
}

void Value::Set(std::string key, Value value) {
    if (type_ != Type::Object) type_ = Type::Object;
    for (auto& kv : obj_) {
        if (kv.first == key) {
            kv.second = std::move(value);
            return;
        }
    }
    obj_.emplace_back(std::move(key), std::move(value));
}

void Value::Push(Value value) {
    if (type_ != Type::Array) type_ = Type::Array;
    arr_.push_back(std::move(value));
}

bool IsValidUtf8(std::string_view text) {
    size_t pos = 0;
    while (pos < text.size()) {
        uint32_t cp = 0;
        if (!DecodeUtf8Scalar(text, pos, cp)) return false;
    }
    return true;
}

bool ParseStrict(std::string_view text, Value& out, std::string& err) {
    err.clear();
    if (text.size() >= 3 && static_cast<unsigned char>(text[0]) == 0xEF &&
        static_cast<unsigned char>(text[1]) == 0xBB && static_cast<unsigned char>(text[2]) == 0xBF) {
        err = "UTF-8 BOM is not allowed";
        return false;
    }
    Parser parser(text);
    return parser.Parse(out, err);
}

std::string Escape(std::string_view text) {
    std::string out;
    out.reserve(text.size() + 8);
    for (const char ch : text) {
        const unsigned char c = static_cast<unsigned char>(ch);
        switch (c) {
            case '"': out += "\\\""; break;
            case '\\': out += "\\\\"; break;
            case '\b': out += "\\b"; break;
            case '\f': out += "\\f"; break;
            case '\n': out += "\\n"; break;
            case '\r': out += "\\r"; break;
            case '\t': out += "\\t"; break;
            default:
                if (c < 0x20) {
                    char buf[8];
                    std::snprintf(buf, sizeof(buf), "\\u%04x", static_cast<unsigned int>(c));
                    out += buf;
                } else {
                    out.push_back(ch);
                }
                break;
        }
    }
    return out;
}

std::string Dump(const Value& value) {
    std::string out;
    DumpValue(value, out);
    return out;
}

}  // namespace ocu::json
