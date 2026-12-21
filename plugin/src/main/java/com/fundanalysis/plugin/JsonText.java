package com.fundanalysis.plugin;

/**
 * JSON 文本工具:把字符串写成 JSON 字符串字面量,从后端的应答里取字段。
 * 插件与后端之间只传几个固定的对象,手写比引入 JSON 库划算。
 */
final class JsonText {

    private static final char[] HEX = "0123456789abcdef".toCharArray();

    private JsonText() {}

    /** 转成 JSON 字符串字面量(带双引号,已转义);value 为 null 时返回 null */
    static String quote(String value) {
        return value == null ? null : appendQuoted(new StringBuilder(value.length() + 2), value).toString();
    }

    /** 往 out 末尾追加 value 的 JSON 字符串字面量(带双引号,已转义) */
    static StringBuilder appendQuoted(StringBuilder out, String value) {
        out.append('"');
        for (int i = 0; i < value.length(); i++) {
            char c = value.charAt(i);
            switch (c) {
                case '"' -> out.append("\\\"");
                case '\\' -> out.append("\\\\");
                case '\n' -> out.append("\\n");
                case '\r' -> out.append("\\r");
                case '\t' -> out.append("\\t");
                case '\b' -> out.append("\\b");
                case '\f' -> out.append("\\f");
                default -> {
                    if (c < 0x20) {
                        out.append("\\u00").append(HEX[c >>> 4]).append(HEX[c & 0xF]);
                    } else {
                        out.append(c);
                    }
                }
            }
        }
        return out.append('"');
    }

    /**
     * JSON 文本里名为 field 的字符串字段的值(已还原转义);没有这个字段,或它不是字符串时返回 null。
     * 只用于后端应答这种固定的小对象,不认层级。
     */
    static String stringField(String json, String field) {
        int at = keyAt(json, field);
        if (at < 0 || at >= json.length() || json.charAt(at) != '"') return null;
        StringBuilder value = new StringBuilder();
        for (int i = at + 1; i < json.length(); i++) {
            char c = json.charAt(i);
            if (c == '"') return value.toString();
            if (c != '\\') {
                value.append(c);
                continue;
            }
            if (++i >= json.length()) break;
            char escaped = json.charAt(i);
            switch (escaped) {
                case 'n' -> value.append('\n');
                case 'r' -> value.append('\r');
                case 't' -> value.append('\t');
                case 'b' -> value.append('\b');
                case 'f' -> value.append('\f');
                case 'u' -> {
                    if (i + 4 < json.length()) {
                        try {
                            value.append((char) Integer.parseInt(json.substring(i + 1, i + 5), 16));
                            i += 4;
                        } catch (NumberFormatException e) {
                            return null; // 反斜杠 u 后面不是四位十六进制:不是合法的 JSON
                        }
                    }
                }
                default -> value.append(escaped); // " \ / 以及其他
            }
        }
        return null; // 没有收尾的引号:不是完整的 JSON
    }

    /** JSON 文本里名为 field 的整数字段的值;没有这个字段,或它不是整数时返回 fallback */
    static long numberField(String json, String field, long fallback) {
        int at = keyAt(json, field);
        if (at < 0) return fallback;
        int end = at;
        while (end < json.length() && (Character.isDigit(json.charAt(end)) || json.charAt(end) == '-')) end++;
        if (end == at) return fallback;
        try {
            return Long.parseLong(json.substring(at, end));
        } catch (NumberFormatException e) {
            return fallback;
        }
    }

    /** field 的值在 json 里从哪里开始(已跳过冒号和空白);没有这个字段返回 -1 */
    private static int keyAt(String json, String field) {
        if (json == null) return -1;
        String key = "\"" + field + "\"";
        for (int from = json.indexOf(key); from >= 0; from = json.indexOf(key, from + key.length())) {
            // 键只可能出现在 { 或 , 后面,免得把值里恰好相同的文字当成键
            int before = from - 1;
            while (before >= 0 && json.charAt(before) == ' ') before--;
            if (before >= 0 && json.charAt(before) != '{' && json.charAt(before) != ',') continue;
            int at = from + key.length();
            while (at < json.length() && json.charAt(at) == ' ') at++;
            if (at < json.length() && json.charAt(at) == ':') {
                do {
                    at++;
                } while (at < json.length() && json.charAt(at) == ' ');
                return at;
            }
        }
        return -1;
    }
}
