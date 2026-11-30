#!/usr/bin/env python3
"""Generate the MRG32K3A_CLIENT_V1 known-answer vectors.

The generator is the T45 reference recurrence (work/audit/t45/mrg_reference.py),
with the CLIENT_BATTLE_ROUTE_V3 ruling 13 argument adapter.  It writes
internal/adapters/combatresolver/clientengine/testdata/mrg32k3a_vectors.json.

Floats are stored as Python float.hex() so every engine compares bits exactly.
Run with .toolchain/bin/python3 -B tools/mrg32k3a_vectors.py.
"""
import hashlib
import hmac
import json
import math
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
TARGET = ROOT / "internal/adapters/combatresolver/clientengine/testdata/mrg32k3a_vectors.json"

POLICY = "MRG32K3A_CLIENT_V1"
DOMAIN = b"gxb-combat/client-stream/v1"
M1, M2 = 4294967087, 4294944443
A12, A13, A21, A23 = 1403580, -810728, 527612, -1370589
MAX_EXACT = 2**53 - 1
MAX_RANDOM = 2**31

CHECKPOINTS = list(range(1, 11)) + [1000, 1000000]


class Reference:
    def __init__(self, words):
        self.seed = list(words)
        self.state = [value % (M1 if index < 3 else M2) for index, value in enumerate(words)]
        for start in (0, 3):
            if self.state[start:start + 3] == [0, 0, 0]:
                self.state[start:start + 3] = [1, 1, 1]
        self.draws = 0
        self.reseeds = 0

    def step(self):
        p1 = (A12 * self.state[1] + A13 * self.state[0]) % M1
        p2 = (A21 * self.state[5] + A23 * self.state[3]) % M2
        self.state = [self.state[1], self.state[2], p1, self.state[4], self.state[5], p2]
        self.draws += 1
        return p1, p2

    def uniform(self):
        p1, p2 = self.step()
        return uniform(p1, p2)

    def random(self, high):
        n = exact(high)
        if n is None or n < 1 or n > MAX_RANDOM:
            raise ValueError("COMBAT_STREAM_ARGUMENT")
        return 1 + math.floor(self.uniform() * n)

    def range(self, low, high):
        a, b = exact(low), exact(high)
        if a is None or b is None or b < a or b - a >= MAX_RANDOM:
            raise ValueError("COMBAT_STREAM_ARGUMENT")
        return a + math.floor(self.uniform() * (b - a + 1))

    def reseed(self, seed):
        if exact(seed) is None:
            raise ValueError("COMBAT_STREAM_ARGUMENT")
        self.reseeds += 1


def uniform(p1, p2):
    numerator = p1 - p2
    if numerator <= 0:
        numerator += M1
    return numerator / (M1 + 1)


def exact(value):
    if value is None or isinstance(value, bool):
        return None
    if isinstance(value, str):
        try:
            value = float(value)
        except ValueError:
            return None
    if isinstance(value, float):
        if math.isnan(value) or math.isinf(value) or math.trunc(value) != value or abs(value) > MAX_EXACT:
            return None
        return int(value)
    if isinstance(value, int):
        if abs(value) > MAX_EXACT:
            return None
        return value
    return None


def hex_float(value):
    return float(value).hex()


def number(value):
    return {"kind": "number", "value": value}


def words_from_root(root):
    digest = hmac.digest(root, DOMAIN, "sha256")
    return digest, list(int.from_bytes(digest[index:index + 4], "big") for index in range(0, 24, 4))


def checkpoints_for(words):
    stream = Reference(words)
    rows = []
    wanted = set(CHECKPOINTS)
    for step in range(1, 1000001):
        p1, p2 = stream.step()
        if step in wanted:
            rows.append({"step": step, "first": p1, "second": p2, "u": hex_float(uniform(p1, p2))})
    return rows


def million_for(words):
    stream = Reference(words)
    sum_first = 0
    sum_second = 0
    last = None
    for _ in range(1000000):
        p1, p2 = stream.step()
        sum_first += p1
        sum_second += p2
        last = (p1, p2)
    assert sum_first < 2**53 and sum_second < 2**53
    return {"steps": 1000000, "sum_first": sum_first, "sum_second": sum_second,
            "first": last[0], "second": last[1], "u": hex_float(uniform(*last))}


def run(name, words):
    return {"name": name, "seed_words": list(words), "checkpoints": checkpoints_for(words), "million": million_for(words)}


def operation(name, stream, call, args):
    before_draws, before_reseeds = stream.draws, stream.reseeds
    record = {"op": call, "args": args}
    try:
        if call == "randomseed":
            value = args[0]["value"] if args and args[0]["kind"] in ("number", "string") else None
            if args and args[0]["kind"] == "nan":
                value = float("nan")
            elif args and args[0]["kind"] == "infinity":
                value = float("inf") * args[0]["value"]
            stream.reseed(value)
            record["expect"] = {"draws": stream.draws, "reseeds": stream.reseeds}
        elif call == "random":
            values = []
            for argument in args:
                if argument["kind"] == "number":
                    values.append(argument["value"])
                elif argument["kind"] == "nan":
                    values.append(float("nan"))
                elif argument["kind"] == "infinity":
                    values.append(float("inf") * argument["value"])
                elif argument["kind"] == "string":
                    values.append(argument["value"])
            if not values:
                u = stream.uniform()
                record["expect"] = {"u": hex_float(u), "draws": stream.draws, "reseeds": stream.reseeds}
            elif len(values) == 1:
                result = stream.random(values[0])
                record["expect"] = {"value": result, "draws": stream.draws, "reseeds": stream.reseeds}
            elif len(values) == 2:
                result = stream.range(values[0], values[1])
                record["expect"] = {"value": result, "draws": stream.draws, "reseeds": stream.reseeds}
            else:
                raise ValueError("COMBAT_STREAM_ARGUMENT")
        else:
            raise AssertionError(call)
    except ValueError as error:
        assert str(error) == "COMBAT_STREAM_ARGUMENT"
        assert stream.draws == before_draws and stream.reseeds == before_reseeds, name
        record["expect"] = {"error": "COMBAT_STREAM_ARGUMENT", "draws": stream.draws, "reseeds": stream.reseeds}
    return record


def case(name, words, operations):
    stream = Reference(words)
    records = []
    for call, args in operations:
        records.append(operation(name, stream, call, args))
    return {"name": name, "seed_words": list(words), "operations": records,
            "final": {"draws": stream.draws, "reseeds": stream.reseeds}}


def t45_seeds():
    # The four seed sets of work/audit/t45/MRG_VECTORS.json, reproduced here so
    # this generator has no dependency on the audit worktree.
    digest, synthetic = words_from_root(bytes(range(32)))
    return {
        "standard_12345": [12345] * 6,
        "zero_triples_repaired": [0] * 6,
        "modulus_minus_one": [M1 - 1] * 3 + [M2 - 1] * 3,
        "synthetic_public_hmac_root": synthetic,
    }, digest


def reduction_root():
    for counter in range(100000):
        root = hashlib.sha256(b"gxb-combat/mrg-reduction-root/%d" % counter).digest()
        digest, words = words_from_root(root)
        if any(word >= M1 for word in words[:3]) or any(word >= M2 for word in words[3:]):
            return root, digest, words
    raise AssertionError("no reduction root")


def main():
    seeds, synthetic_digest = t45_seeds()
    assert synthetic_digest.hex() == "a361616fcc7e975e9a4ba7d16ccc80804255d8954999406503bb46b95ad8d63b"

    runs = []
    for name in ("standard_12345", "zero_triples_repaired", "modulus_minus_one", "synthetic_public_hmac_root"):
        entry = run(name, seeds[name])
        runs.append(entry)
        if name == "standard_12345":
            assert float.fromhex(entry["checkpoints"][0]["u"]) == 0.12701112204657714

    runs.append(run("all_words_max", [2**32 - 1] * 6))
    runs.append(run("exact_moduli_repaired", [M1, M1, M1, M2, M2, M2]))
    runs.append(run("mixed_zero_triples", [0, 0, 1, 0, 0, 0]))

    reduction, reduction_digest, reduction_words = reduction_root()
    seeding = [
        {"name": "t45_synthetic_root", "root_hex": bytes(range(32)).hex(),
         "seed_words": seeds["synthetic_public_hmac_root"]},
        {"name": "reduction_root", "root_hex": reduction.hex(), "seed_words": reduction_words},
    ]
    for entry in seeding:
        stream = Reference(entry["seed_words"])
        first, second = stream.step()
        entry["first"] = {"first": first, "second": second, "u": hex_float(uniform(first, second))}

    singleton = [
        ("randomseed", [number(7)]),
        ("random", []),
        ("random", [number(5), number(5)]),
        ("random", [number(-5), number(-5)]),
        ("random", [number(1)]),
        ("random", [number(2)]),
        ("random", [number(MAX_RANDOM)]),
        ("random", [number(1), number(MAX_RANDOM)]),
        ("random", [number(-MAX_RANDOM), number(-1)]),
        ("random", [number(-100), number(100)]),
        ("random", [number(MAX_EXACT - 10), number(MAX_EXACT)]),
        ("random", [number(-MAX_EXACT), number(-MAX_EXACT + 10)]),
        ("random", [{"kind": "string", "value": "6"}]),
        ("randomseed", [{"kind": "string", "value": "9"}]),
    ]
    errors = [
        ("random", [number(0)]),
        ("random", [number(-1)]),
        ("random", [number(MAX_RANDOM + 1)]),
        ("random", [number(MAX_EXACT)]),
        ("random", [number(1.5)]),
        ("random", [{"kind": "nan"}]),
        ("random", [{"kind": "infinity", "value": 1}]),
        ("random", [{"kind": "infinity", "value": -1}]),
        ("random", [number(1), number(0)]),
        ("random", [number(0), number(MAX_RANDOM)]),
        ("random", [number(1), number(MAX_EXACT)]),
        ("random", [number(-MAX_EXACT), number(MAX_EXACT)]),
        ("random", [number(-MAX_EXACT - 1), number(0)]),
        ("random", [number(1), number(2), number(3)]),
        ("randomseed", [{"kind": "nan"}]),
        ("randomseed", [{"kind": "infinity", "value": 1}]),
        ("randomseed", [number(1.5)]),
        ("randomseed", [number(2**53)]),
        ("randomseed", [number(-2**53)]),

        ("random", []),
        ("random", [number(6)]),
        ("randomseed", [number(0)]),
        ("random", []),
        ("randomseed", [number(-5)]),
        ("random", []),
    ]
    mixed = [
        ("random", [number(10)]),
        ("random", []),
        ("random", [number(0)]),
        ("random", [number(-10), number(-1)]),
        ("random", [number(1), number(MAX_RANDOM)]),
        ("random", [number(1), number(MAX_RANDOM)]),
        ("randomseed", [number(1)]),
        ("randomseed", [number(0)]),
        ("randomseed", [number(1.5)]),
        ("random", []),
        ("random", [number(MAX_EXACT - 1), number(MAX_EXACT)]),
    ]
    cases = [
        case("legal_intervals", [12345] * 6, singleton),
        case("argument_errors", [12345] * 6, errors),
        case("mixed_accounting", [0, 0, 0, 0, 0, 0], mixed),
    ]

    document = {
        "policy": POLICY,
        "domain": DOMAIN.decode(),
        "constants": {"first_modulus": M1, "second_modulus": M2,
                      "multiplier12": A12, "multiplier13": A13, "multiplier21": A21, "multiplier23": A23,
                      "maximum_exact_integer": MAX_EXACT, "maximum_random": MAX_RANDOM},
        "seeding": seeding,
        "runs": runs,
        "cases": cases,
    }
    TARGET.parent.mkdir(parents=True, exist_ok=True)
    TARGET.write_text(json.dumps(document, indent=2) + "\n")
    print("wrote", TARGET, len(TARGET.read_text()), "bytes")
    print("checksum standard_12345 million:", runs[0]["million"])
    print("reduction root:", reduction.hex(), reduction_words)


if __name__ == "__main__":
    main()
