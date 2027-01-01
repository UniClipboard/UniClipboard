"""Search an offline Markdown collection. No model, rubric or network required."""

import argparse
import collections
import math
import os
import re
from pathlib import Path
from urllib.parse import unquote

STOP_WORDS = frozenset(
    ["a", "an", "and", "are", "as", "at", "be", "by", "can", "do", "does", "for", "from", "how", "if", "in", "is", "it", "may", "of", "on", "or", "should", "that", "the", "their", "these", "this", "to", "was", "what", "when", "where", "which", "who", "why", "with"])

GLOSSARY = {
    "默认": "default defaults", "上限": "limit limits maximum max", "字节": "byte bytes",
    "清理": "cleanup", "候选": "candidate candidates", "清单": "manifest", "超时": "timeout deadline",
    "补传": "catch-up", "重连": "reconnect", "扩展": "extension", "窗口": "window",
    "侧栏": "sidebar", "桌面": "desktop", "布局": "layout", "历史": "history",
    "文件": "file", "目录": "directory", "设置": "settings", "请求": "request",
    "提交": "submission submit", "过期": "expiry ttl", "上传": "upload", "重试": "retry",
    "发送": "send", "同步": "sync", "追踪": "trace", "日志": "log logs", "属性": "attribute attributes",
    "缓存": "cache", "配对": "pairing", "身份": "identity", "设备": "device", "握手": "handshake",
    "键盘": "keyboard", "传输": "transfer", "接收": "receive", "安装": "install",
    "权限": "permission", "插件": "plugin", "面板": "panel", "显示": "display",
    "标题": "title", "图标": "icon", "大小": "size", "版本": "version", "文字": "text",
    "列表": "list", "详情": "detail", "抽屉": "drawer", "条目": "entries", "快照": "snapshot",
    "控制": "control", "序号": "sequence", "小写": "lowercase", "长度": "length",
    "查询": "query search", "字段": "field", "文本": "text", "通道": "channel",
    "启动": "startup", "停止": "shutdown", "周期": "period", "间隔": "interval",
    "容量": "capacity", "队列": "queue", "批次": "batch", "并发": "concurrent concurrency",
    "记录": "record", "清除": "clear", "删除": "delete", "保留": "retention retain",
    "资源": "resources", "预算": "budget", "导出": "export", "导入": "import", "报告": "report",
    "诊断": "diagnostics diagnostic", "采样": "sampling sample", "事件": "event events",
    "统计": "metrics", "崩溃": "crash", "异常": "exception",
    "图片": "image", "图像": "image", "剪贴": "clipboard", "复制": "copy", "粘贴": "paste",
    "移动": "mobile", "后台": "background", "前台": "foreground", "主屏": "home",
    "预览": "preview", "预取": "prefetch", "侧边": "sidebar",
    "发布": "release", "构建": "build", "产物": "artifact", "附件": "attachments assets",
    "签名": "signature signing", "校验": "validation checksum", "下载": "download",
    "地址": "address", "认证": "authentication", "信任": "trust", "连接": "connection",
    "会话": "session", "中转": "relay", "票据": "ticket", "通知": "notification",
    "标签": "tag tags", "回调": "callback", "动作": "action",
    "取消": "cancellation", "订阅": "subscription", "分页": "pagination", "截止": "deadline",
    "本地": "local", "服务": "service", "处理": "processor", "策略": "policy", "后端": "backend",
    "方法": "method", "入口": "entry", "端口": "port", "监听": "listener listen", "范围": "range",
    "修订": "revision", "审批": "approval approve", "指纹": "fingerprint", "授权": "authorization",
    "批准": "approval approve", "关联": "binding bindings", "凭据": "credential credentials",
    "实例": "instance instances", "配置": "configuration config", "启用": "enable enabled",
    "禁用": "disable disabled", "静态": "static", "摘要": "digest checksum", "有效": "valid",
    "冲突": "conflict", "更新": "update", "保存": "save", "重放": "replay", "重启": "restart",
    "合并": "merge merged", "分隔": "separator", "原生": "native",
    "可见": "visible visibility", "读取": "read", "选中": "selection selected", "清空": "clear",
    "宿主": "host", "应用": "app application", "共享": "shared share", "视图": "view",
    "刷新": "refresh", "首次": "first initial", "延迟": "delay", "收到": "received",
    "最大": "maximum max", "最小": "minimum min", "缺省": "default", "合法": "valid",
    "路径": "path", "模板": "template", "超出": "exceeded", "序列": "serialization serialized",
    "执行": "execution", "进程": "process", "冷却": "cooldown",
    "指标": "metrics", "确认": "confirmation confirm", "过滤": "filter", "筛选": "filter",
    "商店": "store", "上架": "promotion", "游标": "cursor", "父链": "parent",
    "词项": "term terms", "镜像": "mirror mirrors", "响应": "response", "计费": "billing",
    "供应": "provider", "上报": "report", "接纳": "admission", "显式": "explicit",
    "令牌": "token", "协议": "protocol", "外部": "external", "交付": "delivery", "准入": "admission",
    "分块": "chunk chunks", "内存": "memory", "原始": "original raw", "遥测": "telemetry",
    "来源": "source", "用户": "user", "搜索": "search", "开启": "enabled enable",
    "密钥": "key secret", "秘密": "secret secrets", "撤销": "revoke revocation", "开关": "enabled",
    "载荷": "payload", "数据": "data", "本机": "local", "入站": "inbound", "出站": "outbound",
    "远端": "remote", "写入": "write", "捕获": "capture captured", "标识": "identifier id",
    "目标": "target targets", "格式": "format", "数量": "count number", "状态": "status state",
    "网络": "network", "失败": "failure failed", "错误": "error errors", "回执": "receipt",
    "内容": "content", "运行": "runtime run", "接入": "integration", "存储": "storage",
    "偏好": "preference", "提示": "hint cue", "审计": "audit", "性能": "performance",
    "速率": "rate", "去重": "deduplication dedup", "重置": "reset", "时长": "duration",
    "消息": "message", "注册": "register registration", "退出": "exit", "操作": "operation",
    "恢复": "recovery", "升级": "upgrade update", "链接": "link", "字符": "character characters",
    "毫秒": "milliseconds ms", "分钟": "minutes", "命令": "command", "类型": "type",
    "全局": "global", "分支": "branch", "锁定": "locked lock", "弹窗": "popup",
    "传递": "propagate propagation", "等待": "wait", "自动": "automatic auto", "证书": "certificate",
    "信箱": "mailbox", "正文": "body content", "预热": "prewarm", "隐私": "privacy", "名称": "name",
    "拒绝": "reject rejected", "重复": "duplicate", "聚合": "aggregate aggregation", "交接": "handoff",
    "平台": "platform", "打包": "packaging package", "新建": "create new", "就绪": "ready readiness",
    "远程": "remote", "手动": "manual", "热键": "hotkey shortcut", "快捷": "quick shortcut",
    "声明": "declaration declare", "暂存": "staging stage", "回填": "backfill", "临时": "temporary",
    "重建": "rebuild", "算法": "algorithm", "配额": "quota", "分组": "group", "产品": "product",
    "强制": "force", "渠道": "channel", "证据": "evidence", "前缀": "prefix", "后缀": "suffix",
    "适配": "adapter", "回退": "fallback", "编码": "encoding", "指针": "pointer", "屏幕": "screen",
    "轮询": "poll polling", "端点": "endpoint", "落盘": "persist", "限制": "limit limits",
}


def terms(text):
    tokens = set()
    for phrase in re.findall(r"[a-z0-9_]+(?:[ \t]+[a-z0-9_]+)+", text.lower()):
        words = phrase.split()
        for index in range(1, len(words)):
            pair = words[index - 1:index + 1]
            if STOP_WORDS.isdisjoint(pair):
                tokens.add(" ".join(pair))
    for part in re.findall(r"[a-z0-9_]+(?:[./:-][a-z0-9_]+)*|[\u3400-\u9fff]+", text.lower()):
        if part.isascii():
            tokens.add(part)
            tokens.update(re.split(r"[./:-]", part))
        else:
            tokens.update(part[pos:pos + 2] for pos in range(len(part) - 1))
    return {term for term in tokens if len(term) > 1 and term not in STOP_WORDS}


def code_words(text):
    return set(re.findall("[a-z]{3,}", re.sub(r"([a-z])([A-Z])", r"\1 \2", text).lower()))


def english_question(query):
    if re.match(r"\s*(?:read|consult|refer to|see|open)\b", query, re.IGNORECASE):
        return False
    return ("?" in query and not re.search(r"[`\u3400-\u9fff]", query)
            and len(re.findall(r"\b[a-z]{3,}\b", query)) >= 5)


def word_stem(word):
    if not re.fullmatch("[a-z]{4,}", word):
        return word
    if word.endswith("s") and not word.endswith("ss"):
        word = word[:-1]
    return re.sub("(?<=[a-z]{4})(?:e|ed|ing)$", "", word)


def merge_ranges(ranges):
    merged = []
    for name, left, right in sorted(ranges):
        if merged and merged[-1][0] == name and merged[-1][2] >= left:
            merged[-1][2] = max(merged[-1][2], right)
        else:
            merged.append([name, left, right])
    return merged


def prose(lines):
    fence = None
    for index, line in enumerate(lines):
        marker = re.match(r"^\s*(```+|~~~+)", line)
        if marker and not fence:
            fence = marker[1]
        elif fence and line.strip().startswith(fence):
            fence = None
        elif not fence:
            yield index, line


def headings(lines):
    used = set()
    for index, line in prose(lines):
        heading = re.match(r"^(#{1,6})\s+(.+)", line)
        if not heading:
            continue
        label = re.sub(r"\[([^]]+)\]\([^)]+\)", r"\1", heading[2])
        slug = re.sub(r"[^\w -]", "", label.strip().lower()).replace(" ", "-")
        anchor = slug
        count = 0
        while anchor in used:
            count += 1
            anchor = f"{slug}-{count}"
        used.add(anchor)
        yield index, len(heading[1]), anchor


def explicit_anchors(lines):
    for pos, line in prose(lines):
        for anchor in re.findall(r"""<a (?:name|id)=["']([^"']+)["']""", line):
            yield pos, anchor


def anchors(lines):
    return {slug for _, _, slug in headings(lines)} | {anchor for _, anchor in explicit_anchors(lines)}


def section_bounds(outline, length):
    stack = []
    for pos, depth, _ in outline:
        while stack and stack[-1][1] >= depth:
            yield stack.pop()[0], pos
        stack.append((pos, depth))
    for pos, _ in stack:
        yield pos, length


def linked_text(text, anchor):
    if not anchor:
        return text
    lines = text.splitlines()
    outline = list(headings(lines))
    ends = dict(section_bounds(outline, len(lines)))
    for pos, _, slug in outline:
        if slug == anchor:
            return "\n".join(lines[pos:ends[pos]])
    for pos, slug in explicit_anchors(lines):
        if slug != anchor:
            continue
        following = next((start for start, _, _ in outline if start >= pos), len(lines))
        prefix = re.sub(r"<[^>]*>", "", "\n".join(lines[pos:following])).strip()
        end = following if prefix else ends.get(following, len(lines))
        return "\n".join(lines[pos:end])
    return None


def links(name, lines):
    for _, line in prose(lines):
        for target, anchor, _ in references(name, line):
            yield target, anchor


def references(name, line):
    for label, url in re.findall(r"\[([^\]]*)\]\(([^)\s]+)\)", line):
        if re.match(r"^(?:[a-z]+:|/|<)", url):
            continue
        filename, _, anchor = unquote(url).partition("#")
        target = os.path.normpath(Path(name).parent / filename) if filename else name
        yield target, anchor, label


def window(lines, start, end, hit, budget):
    left = hit
    right = hit + 1
    size = len(lines[hit])
    while size < budget and (left > start or right < end):
        if left > start:
            left -= 1
            size += len(lines[left]) + 1
        if right < end:
            size += len(lines[right]) + 1
            right += 1
    if left - start <= 5:
        left = start
    if end - right <= 10:
        right = end
    return left, right


def context(lines, left, right, allowance):
    remaining = allowance
    while left and len(lines[left - 1]) < remaining:
        left -= 1
        remaining -= len(lines[left]) + 1
    remaining = allowance
    while right < len(lines) and len(lines[right]) < remaining:
        remaining -= len(lines[right]) + 1
        right += 1
    return left, right


class Library:
    def __init__(self, pages, *, whole_files=False):
        self.whole_files = whole_files
        self.pages = {name: text.splitlines() for name, text in sorted(pages.items())}
        self.numbers = {name: number for number, name in enumerate(self.pages, 1)}
        self.blocks = []
        self.aliases = {}
        self.postings = collections.defaultdict(list)
        self.occurrences = collections.defaultdict(list)
        self.word_positions = collections.defaultdict(list)
        self.titles = {}
        self.navigation = collections.defaultdict(list)
        self.labels = collections.defaultdict(set)
        self.outgoing = collections.defaultdict(list)
        self.locations = {}
        self.section_ends = {}
        self.sections = collections.defaultdict(list)
        self.frequency = collections.Counter()
        self.references = collections.defaultdict(set)
        for name, lines in self.pages.items():
            for pos, line in prose(lines):
                routes = list(references(name, line))
                for target, anchor, label in routes:
                    if target not in self.pages:
                        continue
                    if target != name and self.pages[target] and not target.endswith("/README.md"):
                        self.outgoing[name].append((pos, target, anchor, label))
                        if name.endswith("/README.md") and label.strip():
                            self.labels[label.strip().casefold()].add((target, anchor))
                    if anchor:
                        self.references[target, anchor].update(terms(label))
                    hints = terms(label) | code_words(label)
                    if name.endswith("/README.md"):
                        if len({item[0] for item in routes}) == 1:
                            hints.update(terms(re.sub(r"\[([^\]]+)\]\([^)]+\)", r"\1", line)))
                        elif line.startswith("|"):
                            hints.update(terms(line.split("|")[1]))
                    self.navigation[target].append((anchor, hints))
        for name, lines in self.pages.items():
            self.index(name, lines)
        self.variants = collections.defaultdict(set)
        for word in self.frequency:
            if word.isalpha() and word.isascii():
                self.variants[word_stem(word)].add(word)
        for phrase, words in GLOSSARY.items():
            for word in words.split():
                self.variants[word_stem(word)].add(phrase)

    def index(self, name, lines):
        outline = list(headings(lines))
        positions = {anchor: pos for pos, _, anchor in outline}
        self.locations[name] = positions
        for pos, end in section_bounds(outline, len(lines)):
            self.section_ends[name, pos] = end
        self.navigation[name] = [(positions.get(anchor, 0), hints) for anchor, hints in self.navigation[name]]
        self.titles[name] = terms(Path(name).stem.replace("-", " "))
        for pos, depth, _ in outline:
            self.navigation[name].append((pos, terms(lines[pos]) | code_words(lines[pos])))
            if depth == 1:
                self.titles[name].update(terms(lines[pos]))
            elif not name.endswith("/README.md"):
                label = re.sub(r"^#+\s*(?:\d+[. ]+)*", "", lines[pos]).replace("`", "").strip().casefold()
                if len(terms(label)) >= 2:
                    self.sections[name].append((label, pos))
        if not name.endswith("/README.md"):
            text = "\n".join(lines)
            vocabulary = terms(text) | code_words(text) | self.titles[name]
            for _, hints in self.navigation[name]:
                vocabulary.update(hints)
            self.frequency.update(vocabulary)
        boundaries = {0: len(lines)}
        labels = {}
        for start, _, anchor in outline:
            if (name, anchor) in self.references:
                boundaries[start] = self.section_ends[name, start]
                labels[start] = self.references[name, anchor]
                self.aliases[name, start] = labels[start]
        title = ""
        stack = []
        titles = {pos for pos, _, _ in outline}
        for pos, line in enumerate(lines):
            while stack and pos >= stack[-1][1]:
                stack.pop()
            if pos in boundaries:
                stack.append((pos, boundaries[pos]))
            elif not stack:
                stack.append((pos, len(lines)))
            if pos in titles:
                title = line
            if not line.strip():
                continue
            block = len(self.blocks)
            self.blocks.append((name, *stack[-1], pos))
            central = terms(line)
            if not name.endswith("/README.md") and line.count("](") < 2:
                for token in central:
                    self.occurrences[token].append((name, pos))
                for word in code_words(line) - central:
                    self.word_positions[word].append((name, pos))
            neighborhood = terms("\n".join(lines[max(0, pos - 2):pos + 3]))
            heading = terms(title)
            incoming = labels.get(stack[-1][0], set())
            for term in central | neighborhood | heading | incoming:
                weight = (1 if term in central else .58 if term in neighborhood else 0)
                if (line.count("](") > 1 or name.endswith("/README.md")) and term in central:
                    weight *= .45
                self.postings[term].append((block, weight + .75 * (term in heading) + .55 * (term in incoming)))

    def rank(self, query):
        scores = collections.Counter()
        tokens = terms(query)
        identifiers = {term for value in re.findall(r"`([^`\n]+)`", query) for term in terms(value)}
        technical = any(token.isascii() and len(token) >= 3 for token in tokens)
        boosts = {}
        for section, labels in self.aliases.items():
            overlap = labels & tokens
            if len(overlap) >= 2:
                boosts[section] = sum(2.5 if term.isascii() else 4 for term in overlap)
        for term in sorted(tokens):
            matches = self.postings.get(term, ())
            relevance = math.log((len(self.blocks) + 1) / (len(matches) + 1))
            if term in identifiers and term.isascii():
                relevance *= 3
            elif not term.isascii() and technical:
                relevance *= .27
            elif " " in term or any(char in term for char in "._/-") or len(term) >= 10:
                relevance *= 1.5
            for block, weight in matches:
                scores[block] += weight * relevance
        for block in scores:
            scores[block] += boosts.get(self.blocks[block][:2], 0)
        for block, score in scores.most_common():
            name, start, end, pos = self.blocks[block]
            yield (name, start, end, pos), score

    def passages(self, query, covered_terms=()):
        """Rank nine-line neighborhoods by distinct matching terms, ignoring navigation labels."""
        scores = collections.Counter()
        tokens = terms(query)
        translations = {word for token in tokens for word in GLOSSARY.get(token, "").split()}
        subject = terms(re.split(r"[，。；：？,;?]", query, maxsplit=1)[0])
        subject.update(word for token in subject.copy() for word in GLOSSARY.get(token, "").split())
        identifiers = {token for token in tokens if token.isascii() and
                       0 < len(self.occurrences.get(token, ())) <= 50}
        for token in sorted(tokens | translations):
            matches = self.occurrences.get(token, ())
            if not matches:
                continue
            weight = math.log((len(self.blocks) + 1) / (len(matches) + 1))
            if token in identifiers:
                weight *= 3
            elif not token.isascii() and (translations or identifiers):
                weight *= .35
            if token in subject and covered_terms:
                weight *= 1.4
            if token in covered_terms:
                weight *= .45
            covered = set()
            for name, pos in matches:
                for center in range(max(0, pos - 4), min(len(self.pages[name]), pos + 5)):
                    covered.add((name, center))
            for key in sorted(covered):
                scores[key] += weight
        for (name, pos), score in scores.most_common():
            yield name, pos, score

    def related_code(self, text, selected):
        """Find separate sections that discuss several of the same identifiers."""
        positions = collections.defaultdict(set)
        names = {name for name, _, _ in selected}
        code = set(re.findall(r"`([a-zA-Z_][a-zA-Z_0-9.]{3,})`", text))
        for identifier in sorted(code):
            occurrences = self.occurrences.get(identifier.lower(), ())
            if not 1 < len(occurrences) <= 12:
                continue
            for name, pos in occurrences:
                if name not in names or any(page == name and left <= pos < right for page, left, right in selected):
                    continue
                for center in range(max(0, pos - 10), min(len(self.pages[name]), pos + 11)):
                    positions[name, center].add(identifier)
        best = max(positions, key=lambda key: len(positions[key]), default=None)
        return best if best and len(positions[best]) >= 2 else None

    def topics(self, query):
        """Combine page names, menu descriptions and local matches for broad queries."""
        words = terms(query)
        narrative = english_question(query) and not self.named_section(query)
        if narrative:
            words.difference_update(["also", "any", "could", "does", "each", "have", "many", "much", "need", "please", "some", "still", "such", "than", "those", "through", "want", "whether", "will", "would"])
        elif any(word.isascii() and 0 < len(self.occurrences.get(word, ())) < 10 for word in words):
            return []
        subject = terms(re.split(r"[。？?；;]", query, maxsplit=1)[0])
        factors = []
        local = collections.defaultdict(collections.Counter)
        totals = collections.Counter()
        for word in sorted(words):
            if not word.isascii() and word not in GLOSSARY:
                continue
            synonyms = {word, *GLOSSARY.get(word, "").split(), *code_words(word)}
            if narrative:
                synonyms.update(self.variants.get(word_stem(word), ()))
            frequency = max(self.frequency[token] for token in synonyms)
            if not frequency:
                continue
            weight = math.log1p(len(self.pages) / frequency)
            weight *= (1.45 if word in subject else 1) * (1.6 if word.isascii() else 1)
            factors.append((synonyms, weight))
            matches = {position for token in synonyms for index in (self.occurrences, self.word_positions)
                       for position in index.get(token, ())}
            for page in {page for page, _ in matches}:
                totals[page] += weight
            centers = {(page, center) for page, pos in matches
                       for center in range(max(0, pos - 10), min(len(self.pages[page]), pos + 11))}
            for page, center in sorted(centers):
                local[page][center] += weight

        def overlap(tokens):
            return sum(weight for names, weight in factors if names & tokens)

        ranked = []
        for page, title in self.titles.items():
            if page.endswith("/README.md") or not self.pages[page]:
                continue
            menu = 0
            for pos, hints in self.navigation[page]:
                relevance = overlap(hints)
                if relevance:
                    local[page][pos] += relevance * .4
                    menu = max(menu, relevance)
            if local[page]:
                pos, best = local[page].most_common(1)[0]
                rank = best + .8 * overlap(title) + .65 * menu + .25 * totals[page]
                ranked.append((rank, page, pos))
        return sorted(ranked, reverse=True)

    def navigate(self, query, ranges, limit, budget):
        ranked = self.topics(query)
        if not ranked:
            return ranges
        best = ranked[0][0]
        pages = {name for name, _, _ in ranges}
        alternatives = [(name, pos) for score, name, pos in ranked[:3]
                        if name not in pages and score >= .5 * best]
        by_page = {name: (score, pos) for score, name, pos in ranked}
        strong = sum(by_page[name][0] >= .6 * best for name, _ in alternatives)
        keep = max(min(2, len(ranges)), limit - min(2, strong))
        if len(ranges) > keep:
            ranges = sorted(ranges, key=lambda row: by_page.get(row[0], (0, 0))[0], reverse=True)[:keep]
        results = []
        for name, left, right in ranges:
            score, pos = by_page.get(name, (0, 0))
            lines = self.pages[name]
            if score >= .75 * best:
                lower, upper = window(lines, 0, len(lines), pos, budget)
                if lower <= right and left <= upper:
                    left, right = min(left, lower), max(right, upper)
            results.append((name, left, right))
        extra_budget = min(budget, 4800) if english_question(query) else budget
        for name, pos in alternatives[:limit - len(results)]:
            lines = self.pages[name]
            results.append((name, *window(lines, 0, len(lines), pos, extra_budget)))
        return merge_ranges(results)

    def named_section(self, query):
        """Find an unambiguous page and heading mentioned together."""
        text = query.replace("`", "").casefold()
        matches = []
        for name, sections in self.sections.items():
            subject = Path(name).stem.removesuffix("-contract").casefold()
            pattern = re.compile(r"\b" + r"[- ]".join(map(re.escape, subject.split("-"))) + r"\b", re.ASCII)
            if not pattern.search(text):
                continue
            for label, pos in sections:
                if label in text and pattern.search(text.replace(label, " ", 1)):
                    matches.append((name, pos))
        return matches[0] if len(matches) == 1 else None

    def follow_links(self, query, ranges, limit, budget):
        """Follow one hop from the selected passages, keeping explicit page requests first."""
        selected = {name for name, _, _ in ranges}
        named = set()
        for name in self.pages:
            title = Path(name).stem.replace("-", " ")
            if " " in title and re.search(r"\b" + re.escape(title) + r"\b", query, re.IGNORECASE):
                named.add((name, ""))
        choices = {(name, anchor): 100 for name, anchor in named if name not in selected and self.pages[name]}
        if not choices and len(ranges) == limit:
            return ranges
        keys = terms(query)
        keys.update(token for word in keys.copy() for token in GLOSSARY.get(word, "").split())

        def overlap(text):
            return sum(math.log1p(len(self.pages) / max(1, self.frequency[token]))
                       for token in sorted(keys & terms(text)))

        for source, left, right in ranges:
            for pos, name, anchor, label in self.outgoing[source]:
                if name in selected or not left - 8 <= pos < right + 8:
                    continue
                match = overlap(label + "\n" + anchor.replace("-", " "))
                context_score = overlap("\n".join(self.pages[source][max(0, pos - 2):pos + 3]))
                weight = match + .22 * context_score + (2 if match and anchor else 0)
                if weight >= 5:
                    choices[name, anchor] = max(weight, choices.get((name, anchor), 0))

        best_lines = {}
        for (name, anchor), _ in sorted(choices.items(), key=lambda item: (-item[1], item[0])):
            if name in selected:
                continue
            if len(ranges) >= limit:
                if (name, anchor) not in named or limit < 3:
                    break
                counts = collections.Counter(page for page, _, _ in ranges)
                duplicate = next((entry for entry in reversed(ranges) if counts[entry[0]] > 1), None)
                if duplicate is None:
                    break
                ranges.remove(duplicate)
            if not anchor and not best_lines:
                for (page, _, _, hit), _ in self.rank(query):
                    best_lines.setdefault(page, hit)
            pos = self.locations[name].get(anchor, best_lines.get(name, 0))
            lines = self.pages[name]
            ranges.append([name, *window(lines, 0, len(lines), pos, min(budget, 3200))])
            selected.add(name)
        return ranges

    def subtopics(self, query, selected):
        """Recover strong independent matches obscured by a longer question."""
        matches = {}
        for clause in re.split(r"[；;。？?，,]", query):
            if len(terms(clause)) < 2:
                continue
            match = next(self.rank(clause), None)
            if not match:
                continue
            (name, start, end, pos), score = match
            if score < 3 * math.log(len(self.blocks) + 1):
                continue
            if any(page == name and left <= pos < right for page, left, right in selected):
                continue
            key = (name, start, end, pos)
            matches[key] = max(score, matches.get(key, 0))
        return sorted(matches, key=matches.get, reverse=True)

    def supplement(self, query, found, limit, budget):
        """Restore context lost at section boundaries when few identifiers match."""
        if not found:
            return found
        text = "\n".join(line for name, start, end in found for line in self.pages[name][start:end])
        seen = terms(text)
        tokens = terms(query)
        identifiers = {token for token in tokens if token.isascii() and len(token) > 2
                       and " " not in token and token in self.occurrences}
        pages = {name for name, _, _ in found}
        phrases = {term for term in tokens - seen if " " in term}
        sparse = len(identifiers & seen) < 6 or any(
            name in pages for term in phrases for name, _ in self.occurrences.get(term, ()))
        expanded = []
        allowance = min(budget // 4, budget // (2 * len(found))) if sparse else 0
        for name, left, right in found:
            lines = self.pages[name]
            remaining = budget - sum(len(line) + 1 for line in lines[left:right])
            start, end = context(lines, left, right, min(allowance, remaining // 2))
            expanded.append((name, start, end))
        if len(expanded) < limit and sparse:
            related = self.related_code(text, expanded)
            if related:
                name, hit = related
                lines = self.pages[name]
                expanded.append((name, *window(lines, 0, len(lines), hit, min(budget, 2400))))
        if len(expanded) < limit:
            for name, start, end, hit in self.subtopics(query, expanded):
                if any(page == name and left <= hit < right for page, left, right in expanded):
                    continue
                expanded.append((name, *window(self.pages[name], start, end, hit, min(budget, 3200))))
                if len(expanded) >= limit:
                    break
        return expanded

    def steps(self, query, limit=4, budget=11000):
        yield query, self.search(query, limit, budget)

    def search(self, query, limit=4, budget=11000):
        """Keep the best linked sections and use spare slots for weak or untranslated matches."""
        if limit <= 0:
            return []
        direct = self.labels.get(query.strip().casefold(), ())
        if len(direct) == 1:
            name, anchor = next(iter(direct))
            lines = self.pages[name]
            pos = self.locations[name].get(anchor, 0)
            return self.excerpts([(name, *window(lines, 0, len(lines), pos, budget))])
        parts = [part for part in re.split(r"[；;]|，以及", query) if terms(part)]
        if len(parts) >= limit:
            parts = []
        found = []
        expand = False
        for part in (parts if len(parts) > 1 else []) + [query]:
            best = None
            for (name, start, end, hit), score in self.rank(part):
                if best is None:
                    best = score
                    expand = part == query and best < 4 * math.log(len(self.blocks) + 1)
                elif score < best * .82:
                    break
                if any(item[0] == name and item[1] <= hit < item[2] for item in found):
                    continue
                allowance = budget if part != query or not found else min(budget, 2400)
                left, right = window(self.pages[name], start, end, hit, allowance)
                found.append((name, left, right))
                if len(found) >= limit:
                    break
                if part != query or (expand and len(found) >= 2):
                    break
            if len(found) >= limit:
                break
        if len(found) < limit and (expand or not found or len(parts) < 2):
            seen = set()
            if found and not expand:
                for name, left, right in found:
                    seen.update(terms("\n".join(self.pages[name][left:right])))
            best = None
            for name, hit, score in self.passages(query, seen):
                if best is None:
                    best = score
                if score < best * (.95 if seen else .45) or len(found) >= limit:
                    break
                if any(page == name and left <= hit < right for page, left, right in found):
                    continue
                lines = self.pages[name]
                left, right = window(lines, 0, len(lines), hit, min(2400, budget))
                found.append((name, left, right))
                if seen:
                    break
        ranges = merge_ranges(self.supplement(query, found, limit, budget))
        aligned = []
        for name, left, right in self.navigate(query, ranges, limit, budget):
            if (aligned and aligned[-1][0] == name and
                    sum(len(line) + 1 for line in self.pages[name][aligned[-1][2]:left]) <= budget // 4):
                aligned[-1][2] = right
            else:
                aligned.append([name, left, right])
        section = self.named_section(query)
        if section:
            name, pos = section
            if not any(page == name and left <= pos < right for page, left, right in aligned):
                lines = self.pages[name]
                end = self.section_ends[name, pos]
                aligned.insert(0, [name, *window(lines, pos, end, pos, budget)])
                aligned = merge_ranges(aligned[:limit])
        return self.excerpts(self.follow_links(query, aligned, limit, budget))

    def excerpts(self, merged):
        if self.whole_files:
            merged = [(name, 0, len(self.pages[name])) for name in sorted({row[0] for row in merged})]
        return [{"page": name, "number": self.numbers[name], "start": left + 1,
                 "end": right, "text": "\n".join(self.pages[name][left:right])}
                for name, left, right in merged]


def render(hits):
    if not hits:
        return "No matching passages."
    return "\n\n".join(f"[{hit['number']}] {hit['page']} L{hit['start']}-L{hit['end']}\n"
                       f"{hit['text']}" for hit in hits)


def documents():
    return {str(path): path.read_text() for folder in ("docs/architecture", "docs/contracts")
            for path in Path(folder).rglob("*.md") if not path.is_symlink()}


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("query", help="Separate subtopics with a semicolon")
    parser.add_argument("--compact", action="store_true")
    parser.add_argument("--whole-files", action="store_true", help="Read each selected page in full")
    args = parser.parse_args()
    collection = Library(documents(), whole_files=args.whole_files)
    print(render(collection.search(args.query, 3, 2700) if args.compact else collection.search(args.query)))
