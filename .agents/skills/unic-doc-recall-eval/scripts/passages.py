"""Optional second lookup over body text and the enclosing Markdown headings."""

import collections
import math
import re
import statistics
from pathlib import Path

from lookup import GLOSSARY, STOP_WORDS, Library, code_words, headings, terms, word_stem


def vocabulary(text):
    return {word_stem(word) for word in terms(text) | code_words(text)
            if word not in STOP_WORDS and not word.isdigit()}


class PassageSearch(Library):
    def __init__(self, pages, *, linked=False):
        super().__init__(pages)
        self.linked = linked
        self.synonyms = collections.defaultdict(set)
        for phrase, words in GLOSSARY.items():
            for word in words.split():
                self.synonyms[word_stem(word)].add(phrase)
                self.synonyms[phrase].add(word_stem(word))
        self.regions = []
        self.lengths = {}
        self.matches = collections.defaultdict(list)
        self.content = {}
        for name, lines in self.pages.items():
            if not name.endswith("/README.md"):
                self.index_regions(name, lines)
        if self.linked:
            self.index_links()

    def index_links(self):
        self.mean_length = statistics.mean(self.lengths.values()) if self.lengths else 1
        self.destinations = collections.defaultdict(list)
        for source, entries in self.outgoing.items():
            for pos, name, anchor, label in entries:
                context = vocabulary(re.sub(r"\]\([^)]+\)", "]", self.pages[source][pos]))
                target = vocabulary(label + "\n" + anchor.replace("-", " "))
                for word in target | context:
                    weight = float(word in target) + .5 * (word in context)
                    self.destinations[word].append(((name, anchor), weight))

    def index_regions(self, name, lines):
        title = vocabulary(Path(name).stem.replace("-", " "))
        content = [vocabulary(re.sub(r"\]\([^)]+\)", "]", line)) for line in lines]
        self.content[name] = content
        outline = {pos: depth for pos, depth, _ in headings(lines)}
        for pos, depth in outline.items():
            if depth == 1:
                title.update(content[pos])
        parents = []
        for pos in range(len(lines)):
            if pos in outline:
                while parents and parents[-1][0] >= outline[pos]:
                    parents.pop()
                parents.append((outline[pos], content[pos]))
            if pos % 6:
                continue
            labels = set.union(title, *(words for _, words in parents))
            body = set.union(*content[max(0, pos - 7):pos + 8])
            index = len(self.regions)
            self.regions.append((name, pos))
            if self.linked:
                self.lengths[name, pos] = len(body)
            for word in body | labels:
                weight = float(word in body) + .6 * (word in labels)
                self.matches[word].append((index, weight))

    def term_matches(self, word, postings):
        matches = collections.Counter()
        for synonym in sorted({word, *self.synonyms.get(word, ())}):
            for index, weight in postings.get(synonym, ()):
                matches[index] = max(matches[index], weight if word == synonym else .7 * weight)
        return matches

    def rank_regions(self, query):
        subject = vocabulary(re.split(r"[。？，；：,;?]|\.\s", query, maxsplit=1)[0])
        scores = collections.Counter()
        for word in sorted(vocabulary(query)):
            matches = self.term_matches(word, self.matches)
            if not matches:
                continue
            value = math.log1p(len(self.regions) / len(matches))
            if word in subject:
                value *= 1.45
            if not word.isascii() and word not in self.synonyms:
                value *= .5
            for index, weight in matches.items():
                scores[index] += value * weight
        for index, score in scores.most_common():
            yield score, *self.regions[index]

    def rank_destinations(self, query, regions):
        """Compare section links and body matches on a common relative scale."""
        ranked = []
        peaks = {}
        for score, name, pos in regions:
            length = self.lengths[name, pos]
            adjusted = score / math.sqrt(.5 + .5 * length / max(1, self.mean_length))
            ranked.append((adjusted, name, pos))
        best = max(ranked, default=(1,))[0]
        combined = []
        for score, name, pos in sorted(ranked, reverse=True):
            peaks.setdefault(name, pos)
            combined.append((score / best, name, pos))
        links = collections.Counter()
        for word in sorted(vocabulary(query)):
            matches = self.term_matches(word, self.destinations)
            for target, weight in matches.items():
                links[target] += weight * math.log1p(len(self.pages) / len(matches))
        best = max(links.values(), default=1)
        for (name, anchor), score in links.items():
            pos = self.locations[name].get(anchor, peaks.get(name, 0))
            combined.append((score / best, name, pos))
        return sorted(combined, reverse=True)

    def uncovered(self, name, pos, visible, budget):
        lines = self.pages[name]
        start, end = pos, pos + 1
        remaining = budget - len(lines[pos])
        while remaining > 0:
            previous = remaining
            if start and (name, start - 1) not in visible and len(lines[start - 1]) < remaining:
                start -= 1
                remaining -= len(lines[start]) + 1
            if end < len(lines) and (name, end) not in visible and len(lines[end]) < remaining:
                remaining -= len(lines[end]) + 1
                end += 1
            if previous == remaining:
                break
        return start, end

    def followup(self, query, primary, limit, budget, *, destinations=False):
        visible = {(hit["page"], pos) for hit in primary for pos in range(hit["start"] - 1, hit["end"])}
        specific = {word for word in vocabulary(query)
                    if word.isascii() and 0 < len(self.matches.get(word, ())) < 12}
        found = set()
        for name, pos in visible:
            if name in self.content:
                found.update(specific & self.content[name][pos])
        if len(found) >= 3:
            return None
        selected = {}
        best = None
        ranked = self.rank_regions(query)
        if destinations:
            ranked = self.rank_destinations(query, ranked)
        for score, name, pos in ranked:
            if best is None:
                best = score
            if score < .5 * best or len(selected) >= limit:
                break
            if name in selected or (name, pos) in visible or len(self.pages[name][pos]) > budget:
                continue
            start, end = self.uncovered(name, pos, visible, budget)
            if end - start >= 3:
                selected[name] = (start, end)
        return self.excerpts([(name, start, end) for name, (start, end) in selected.items()])

    def steps(self, query, limit=4, budget=11000):
        primary = super().search(query, limit, budget)
        yield query, primary
        if limit <= 0 or len(self.labels.get(query.strip().casefold(), ())) == 1:
            return
        if self.named_section(query) and not re.search(r"[。；;]|[?？].+", query):
            return
        extra = self.followup(query, primary, min(limit, 4), min(budget, 3600))
        if extra is None:
            return
        yield "body and heading search: " + query, extra
        if self.linked:
            linked = self.followup(query, primary + extra, min(limit, 4), min(budget, 2400), destinations=True)
            if linked is not None:
                yield "link and passage search: " + query, linked

    def search(self, query, limit=4, budget=11000):
        return [hit for _, hits in self.steps(query, limit, budget) for hit in hits]
