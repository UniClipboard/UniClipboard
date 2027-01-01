"""Optional local multilingual search. Model files are never fetched by the runner."""

import bisect
import collections
import math
import os
import re
from pathlib import Path

from acceptance import digest, ensure
from lookup import Library, headings, merge_ranges, render
from passages import PassageSearch, vocabulary


TOKENIZER = "tokenizer.json"
MODEL = "model_qint8_avx512_vnni.onnx"
HASHES = {
    TOKENIZER: "0b44a9d7b51c3c62626640cda0e2c2f70fdacdc25bbbd68038369d14ebdf4c39",
    MODEL: "dd476dd0c2514e9b9be83aeb3853fac0763e0bdf4a71645407587d77c48a2d88",
}


def segments(name, lines, tokenizer):
    outline = {pos: depth for pos, depth, _ in headings(lines)}
    body, offsets, titles, stack = [], [], [], []
    length = 0
    for pos, line in enumerate(lines):
        line = re.sub(r"\]\([^)]+\)", "]", line).strip()
        if pos in outline:
            while stack and stack[-1][0] >= outline[pos]:
                stack.pop()
            stack.append((outline[pos], line.strip("# ")))
        labels = " / ".join(label for _, label in stack)
        titles.append(labels or Path(name).stem.replace("-", " "))
        offsets.append(length)
        body.append(line)
        length += len(line) + 1
    text = "\n".join(body)
    positions = tokenizer.encode(text, add_special_tokens=False).offsets
    for start in range(0, len(positions), 96):
        stop = min(start + 160, len(positions))
        center = positions[(start + stop) // 2][0]
        pos = bisect.bisect_right(offsets, center) - 1
        excerpt = text[positions[start][0]:positions[stop - 1][1]]
        yield pos, "passage: " + titles[pos][:180] + "\n" + excerpt
        if stop == len(positions):
            break


def routes(library):
    found = {}
    for entries in library.outgoing.values():
        for _, name, anchor, label in entries:
            if anchor not in library.locations[name] or len(label) < 3:
                continue
            pos = library.locations[name][anchor]
            title = library.pages[name][pos].lstrip("# ")
            subject = Path(name).stem.removesuffix("-contract").replace("-", " ")
            found[name, pos, f"passage: {subject} / {label} / {title}"] = None
    return list(found)


class Encoder:
    def __init__(self, directory):
        try:
            import numpy as np
            import onnxruntime
            import tokenizers
        except ImportError as error:
            raise ValueError("install the optional semantic retrieval dependencies") from error
        ensure((np.__version__, onnxruntime.__version__, tokenizers.__version__) == ("2.6.0", "1.32.0", "0.21.4"),
               "semantic retrieval library versions differ from the frozen configuration")
        self.np = np
        assets = Path(os.environ.get("UNIC_DOC_ENCODER", directory.parent / "e5-small"))
        for name, expected in HASHES.items():
            ensure(digest((assets / name).read_bytes()) == expected, f"unexpected encoder file {name}")
        self.tokenizer = tokenizers.Tokenizer.from_file(str(assets / TOKENIZER))
        self.tokenizer.no_padding()
        self.tokenizer.no_truncation()
        options = onnxruntime.SessionOptions()
        options.intra_op_num_threads = 4
        options.inter_op_num_threads = 1
        self.model = onnxruntime.InferenceSession(str(assets / MODEL), sess_options=options,
                                                 providers=["CPUExecutionProvider"])

    def encode(self, texts):
        np = self.np
        values = self.tokenizer.encode_batch(texts, add_special_tokens=False)
        sequences = [[0] + value.ids[:254] + [2] for value in values]
        tokens = np.full((len(sequences), max(map(len, sequences))), 1, dtype=np.int64)
        for index, row in enumerate(sequences):
            tokens[index, :len(row)] = row
        mask = (tokens != 1).astype(np.int64)
        inputs = {"input_ids": tokens, "attention_mask": mask, "token_type_ids": np.zeros_like(tokens)}
        hidden = self.model.run(None, inputs)[0]
        pooled = np.einsum("btd,bt->bd", hidden, mask.astype(np.float32))
        return pooled / np.linalg.norm(pooled, axis=1, keepdims=True)

    def freeze(self, path, pages, *, packed=False):
        regions = [(index, pos, text) for index, name in enumerate(sorted(pages))
                   if not name.endswith("/README.md")
                   for pos, text in segments(name, pages[name].splitlines(), self.tokenizer)]
        ensure(regions, "cannot encode empty documents")
        groups = [self.encode([text for _, _, text in regions[start:start + 16]])
                  for start in range(0, len(regions), 16)]
        extra = {}
        if packed:
            labels = [text for _, _, text in routes(Library(pages))]
            batches = [self.encode(labels[start:start + 32]) for start in range(0, len(labels), 32)]
            extra["routes"] = self.np.concatenate(batches) if batches else self.np.empty((0, 384))
        with path.open("xb") as stream:
            self.np.savez(stream, places=[(index, pos) for index, pos, _ in regions],
                          vectors=self.np.concatenate(groups), **extra)

    def load(self, path, pages):
        names = sorted(pages)
        with self.np.load(path, allow_pickle=False) as data:
            self.routes = data["routes"] if "routes" in data else None
            self.places = [(names[index], int(pos)) for index, pos in data["places"]]
            self.vectors = data["vectors"]
        ensure(self.vectors.shape == (len(self.places), 384) and self.np.isfinite(self.vectors).all(),
               "invalid frozen semantic index")
        return self

    def nearest(self, query, count):
        ranks = self.vectors @ self.query_vector(query)
        return [self.places[index] for index in self.np.argsort(-ranks, kind="stable")[:count]]

    def query_vector(self, query):
        cached = getattr(self, "_cached_query", None)
        if cached is not None and cached[0] == query:
            return cached[1]
        vector = self.encode(["query: " + query])[0]
        self._cached_query = (query, vector)
        return vector

    def nearest_routes(self, query, count):
        ranks = self.routes @ self.query_vector(query)
        return self.np.argsort(-ranks, kind="stable")[:count]


class SemanticSearch(PassageSearch):
    def __init__(self, pages, encoder):
        super().__init__(pages, linked=True)
        self.encoder = encoder

    def steps(self, query, limit=4, budget=11000):
        visible = set()
        prior = list(super().steps(query, limit, budget))
        for command, hits in prior:
            visible.update((hit["page"], pos) for hit in hits for pos in range(hit["start"] - 1, hit["end"]))
            yield command, hits
        if limit <= 0 or not query.strip():
            return
        depth, size, per_page = (4, 1200, 1) if len(prior) == 1 else (36, 4800, 2)
        allowance = min(budget, size)
        counts = collections.Counter()
        selected = []
        for name, pos in self.encoder.nearest(query, depth):
            if counts[name] >= per_page or (name, pos) in visible or len(self.pages[name][pos]) > allowance:
                continue
            start, end = self.uncovered(name, pos, visible, allowance)
            if end - start >= 3:
                selected.append((name, start, end))
                counts[name] += 1
                visible.update((name, line) for line in range(start, end))
                if len(selected) == min(4, limit):
                    break
        yield "semantic search: " + query, self.excerpts(selected)


class PackedSearch(SemanticSearch):
    def __init__(self, pages, encoder):
        super().__init__(pages, encoder)
        self.targets = [(name, pos) for name, pos, _ in routes(self)]
        ensure(encoder.routes is not None and encoder.routes.shape == (len(self.targets), 384)
               and encoder.np.isfinite(encoder.routes).all(), "invalid frozen route index")

    def supplements(self, query, visible, room, budget):
        if room <= 0 or not self.targets:
            return
        for index in self.encoder.nearest_routes(query, 48):
            name, pos = self.targets[index]
            lines = self.pages[name]
            stop = self.section_ends[name, pos]
            while pos < stop and ((name, pos) in visible or not lines[pos].strip()):
                pos += 1
            if pos == stop:
                continue
            end = pos
            remaining = min(budget, 2400)
            while end < stop and (name, end) not in visible and len(lines[end]) < remaining:
                remaining -= len(lines[end]) + 1
                end += 1
            if end - pos < 3:
                continue
            yield [name, pos, end]
            visible.update((name, row) for row in range(pos, end))
            room -= 1
            if not room:
                break

    def steps(self, query, limit=4, budget=11000):
        runs = list(super().steps(query, limit, budget))
        if len(runs) != 4:
            yield from runs
            return
        origins = {(hit["page"], hit["start"] - 1): stage
                   for stage, (_, hits) in enumerate(runs) for hit in hits}
        ranges = merge_ranges([(hit["page"], hit["start"] - 1, hit["end"])
                               for _, hits in runs for hit in hits])

        def owner(name, start, end):
            return min((origins.get((name, row), 3) for row in range(start, end)), default=3)

        available = min(limit, 4) - sum(owner(*region) == 3 for region in ranges)
        visible = {(name, row) for name, start, end in ranges for row in range(start, end)}
        ranges.extend(self.supplements(query, visible, available, budget))
        grouped = [[] for _ in runs]
        for region in merge_ranges(ranges):
            grouped[owner(*region)].append(region)
        for (command, _), regions in zip(runs, grouped):
            yield "packed: " + command, self.excerpts(regions)


class BoundedSearch(PackedSearch):
    """Expand cross-references in the current local results without another query."""

    def linked_sections(self, query, runs):
        weights = {}
        for word in sorted(vocabulary(query)):
            frequency = len(self.matches.get(word, ()))
            value = math.log1p(len(self.regions) / (1 + frequency))
            weights[word] = value
            for synonym in self.synonyms.get(word, ()):
                weights.setdefault(synonym, value * .7)

        def relevance(text):
            tokens = vocabulary(text)
            return sum(weights[word] for word in sorted(tokens & weights.keys())) / math.sqrt(1 + len(tokens) / 60)

        scores = collections.Counter()
        for stage, (_, hits) in enumerate(runs):
            for hit in hits:
                source = hit["page"]
                for row, name, anchor, label in self.outgoing[source]:
                    if not anchor or not hit["start"] - 1 <= row < hit["end"]:
                        continue
                    pos = self.locations[name].get(anchor)
                    if pos is None:
                        continue
                    lines = self.pages[name]
                    end = min(pos + 8, self.section_ends[name, pos])
                    score = relevance(label + " " + anchor.replace("-", " ") + " " + lines[pos])
                    score += .5 * relevance(self.pages[source][row])
                    score += .5 * relevance("\n".join(lines[pos:end]))
                    if score > 0:
                        scores[name, pos] = max(scores[name, pos], score / (1 + stage * .25))
        return [target for target, _ in scores.most_common()]

    def steps(self, query, limit=4, budget=11000):
        runs = list(super().steps(query, limit, budget))
        hits = [hit for _, items in runs for hit in items]
        allowance = min(3200, len(render(hits)) // 20)
        if len(runs) < 2 or allowance < 300 or limit <= 0:
            yield from runs
            return
        ranges = merge_ranges([(hit["page"], hit["start"] - 1, hit["end"]) for hit in hits])
        capacity = len(runs) * min(limit, 4)
        added = 0
        visible = {(name, row) for name, start, end in ranges for row in range(start, end)}
        for name, start in self.linked_sections(query, runs):
            lines = self.pages[name]
            stop = self.section_ends[name, start]
            while start < stop and (name, start) in visible:
                start += 1
            end = start
            size = min(1800, budget, allowance)
            remaining = size
            while end < stop and (name, end) not in visible and len(lines[end]) < remaining:
                remaining -= len(lines[end]) + 1
                end += 1
            if end - start < 2 or not any(line.strip() for line in lines[start:end]):
                continue
            expanded = merge_ranges([*ranges, [name, start, end]])
            if len(expanded) > capacity:
                continue
            ranges = expanded
            visible.update((name, row) for row in range(start, end))
            allowance -= size - remaining
            added += 1
            if added == 2 or allowance < 300:
                break
        if not added and (len(runs) == 2 or len(ranges) >= capacity):
            yield from runs
            return
        groups = [[] for _ in runs]
        additions = []
        for name, start, end in ranges:
            origin = next((stage for stage, (_, items) in enumerate(runs)
                           if any(hit["page"] == name and start <= hit["start"] - 1 < end for hit in items)), None)
            target = additions if origin is None else groups[origin]
            target.append((name, start, end))
        for region in additions:
            next(group for group in reversed(groups) if len(group) < min(limit, 4)).append(region)
        for (command, _), group in zip(runs, groups):
            yield "bounded: " + command, self.excerpts(group)
