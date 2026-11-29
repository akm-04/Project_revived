#!/usr/bin/env python3
"""One command for the asset lane's real-client activity screenshots.

Reuses (or boots) the gxb30 emulator, force-starts the installed client, taps through
the title and any update/login prompts into the lobby, opens Activity and photographs
each requested tab. State, screenshots and timings land in DIR/SHOTS.json.
"""

import argparse
import json
import os
import re
import shutil
import subprocess
import sys
import time
from datetime import datetime, timezone
from pathlib import Path

import numpy as np
from PIL import Image

SERIAL = os.environ.get('ASSET_SHOT_SERIAL', 'emulator-5554')
PACKAGE = 'com.carolgames.gxb'
DEFAULT_COMPONENT = 'com.carolgames.gxb/org.cocos2dx.lua.AppActivity'
DESIGN_WIDTH = 2280
STABLE_SECONDS = 2.0
STABLE_DIFFERENCE = 2.0
READY_TIMEOUT = 30.0
BOOT_TIMEOUT = 240.0
TAP_LIMIT = 40
ICON_SCALE = 1.5
REFERENCE_THRESHOLD = 0.78
ACTIVITY_ASSET = '/data/data/{package}/files/{package}/res/images/activities/{tab}.png'
SECRET_LINE = re.compile(r'xydsdk|password|pwd|token', re.IGNORECASE)


def find_root():
    candidate = Path(__file__).resolve().parent
    for _ in range(8):
        if (candidate / '.toolchain' / 'bin' / 'python3').exists():
            return candidate
        candidate = candidate.parent
    raise SystemExit('asset_emulator_shot: cannot find the repository root above this script')


ROOT = find_root()
ANDROID = ROOT / 'tmp' / 'android'
ADB = Path(os.environ.get('ASSET_SHOT_ADB') or ANDROID / 'sdk' / 'platform-tools' / 'adb')
EMULATOR = Path(os.environ.get('ASSET_SHOT_EMULATOR') or ANDROID / 'sdk' / 'emulator' / 'emulator')
REFS = Path(__file__).resolve().parent / 'emulator_refs'
TESSERACT = shutil.which('tesseract')
START = time.monotonic()


def log(message):
    print(f'[{time.monotonic() - START:6.1f}s] {message}', flush=True)


class ShotError(Exception):
    pass


class LoginRequired(ShotError):
    pass


class CrashDetected(ShotError):
    def __init__(self, reason):
        super().__init__(reason)
        self.reason = reason


def run_adb(arguments, timeout=60, binary=False):
    command = [str(ADB), '-s', SERIAL, *arguments]
    try:
        result = subprocess.run(command, capture_output=True, timeout=timeout)
    except subprocess.TimeoutExpired:
        raise ShotError(f'adb {" ".join(arguments)} timed out after {timeout}s')
    if result.returncode != 0:
        message = result.stderr.decode('utf-8', 'replace').strip() or result.stdout.decode('utf-8', 'replace').strip()
        raise ShotError(f'adb {" ".join(arguments)} failed: {message}')
    return result.stdout if binary else result.stdout.decode('utf-8', 'replace')


def adb_devices():
    result = subprocess.run([str(ADB), 'devices'], capture_output=True, timeout=30)
    return result.stdout.decode('utf-8', 'replace')


def device_present():
    for line in adb_devices().splitlines()[1:]:
        fields = line.split()
        if len(fields) >= 2 and fields[0] == SERIAL and fields[1] == 'device':
            return True
    return False


def start_emulator(log_path):
    environment = dict(os.environ)
    environment.update({
        'ANDROID_SDK_ROOT': str(ANDROID / 'sdk'),
        'ANDROID_HOME': str(ANDROID / 'sdk'),
        'ANDROID_USER_HOME': str(ANDROID / 'home'),
        'ANDROID_EMULATOR_HOME': str(ANDROID / 'home'),
        'ANDROID_AVD_HOME': str(ANDROID / 'home' / 'avd'),
    })
    log_file = log_path.open('wb')
    process = subprocess.Popen(
        [str(EMULATOR), '-avd', 'gxb30', '-no-window', '-no-audio', '-no-boot-anim',
         '-no-snapshot', '-gpu', 'swangle_indirect'],
        env=environment, stdout=log_file, stderr=subprocess.STDOUT, start_new_session=True)
    deadline = time.monotonic() + BOOT_TIMEOUT
    while time.monotonic() < deadline:
        if device_present():
            try:
                booted = run_adb(['shell', 'getprop', 'sys.boot_completed'], timeout=10).strip()
            except ShotError:
                booted = ''
            if booted == '1':
                return process
        time.sleep(1.0)
    process.terminate()
    raise ShotError(f'the emulator did not boot within {BOOT_TIMEOUT:.0f}s; see {log_path}')


def stop_emulator():
    try:
        run_adb(['emu', 'kill'], timeout=30)
    except ShotError:
        pass
    deadline = time.monotonic() + 30
    while time.monotonic() < deadline:
        if not device_present():
            return
        time.sleep(1.0)


def resolve_component():
    try:
        output = run_adb(['shell', 'cmd', 'package', 'resolve-activity', '--brief', PACKAGE], timeout=20)
    except ShotError:
        return DEFAULT_COMPONENT
    for line in reversed(output.strip().splitlines()):
        line = line.strip()
        if '/' in line and PACKAGE in line:
            return line
    return DEFAULT_COMPONENT


def scaled_box(box, width):
    factor = width / DESIGN_WIDTH
    left, top, right, bottom = box
    return (round(left * factor), round(top * factor), round(right * factor), round(bottom * factor))


def take_screen(path):
    data = run_adb(['exec-out', 'screencap', '-p'], timeout=60, binary=True)
    if not data.startswith(b'\x89PNG\r\n\x1a\n'):
        raise ShotError('adb screencap did not return a PNG')
    path.write_bytes(data)
    with Image.open(path) as opened:
        image = opened.convert('L')
    if image.height > image.width:
        image = image.rotate(-90, expand=True)
    return np.asarray(image, dtype=np.float64), image.size


def screen_text(path, region=None, psm=6, scale=1.0, whitelist=None):
    if not TESSERACT:
        return ''
    with Image.open(path) as opened:
        image = opened.convert('L')
    if image.height > image.width:
        image = image.rotate(-90, expand=True)
    if region is not None:
        image = image.crop(scaled_box(region, image.width))
    if abs(scale - 1.0) > 0.01:
        image = image.resize((round(image.width * scale), round(image.height * scale)), Image.LANCZOS)
    temporary = path.with_name('.ocr.png')
    image.save(temporary)
    command = [TESSERACT, str(temporary), '-', '--psm', str(psm)]
    if whitelist:
        command += ['-c', f'tessedit_char_whitelist={whitelist}']
    try:
        result = subprocess.run(command, capture_output=True, timeout=60)
    except (OSError, subprocess.SubprocessError):
        return ''
    return result.stdout.decode('utf-8', 'replace')


def screen_words(path, region):
    if not TESSERACT:
        return []
    with Image.open(path) as opened:
        image = opened.convert('L')
    if image.height > image.width:
        image = image.rotate(-90, expand=True)
    left, top, right, bottom = scaled_box(region, image.width)
    image = image.crop((left, top, right, bottom))
    image = image.resize((image.width * 2, image.height * 2), Image.LANCZOS)
    temporary = path.with_name('.ocr.png')
    image.save(temporary)
    try:
        result = subprocess.run([TESSERACT, str(temporary), '-', '--psm', '6', 'tsv'],
                                capture_output=True, timeout=60)
    except (OSError, subprocess.SubprocessError):
        return []
    lines = {}
    for row in result.stdout.decode('utf-8', 'replace').splitlines()[1:]:
        fields = row.split('\t')
        if len(fields) != 12 or not fields[11].strip():
            continue
        key = (fields[2], fields[3], fields[4])
        entry = lines.setdefault(key, {'words': [], 'left': 10 ** 9, 'top': 10 ** 9, 'right': 0, 'bottom': 0})
        word_left = int(fields[6]) // 2 + left
        word_top = int(fields[7]) // 2 + top
        word_right = word_left + int(fields[8]) // 2
        word_bottom = word_top + int(fields[9]) // 2
        entry['words'].append(fields[11].strip())
        entry['left'] = min(entry['left'], word_left)
        entry['top'] = min(entry['top'], word_top)
        entry['right'] = max(entry['right'], word_right)
        entry['bottom'] = max(entry['bottom'], word_bottom)
    ordered = sorted(lines.values(), key=lambda entry: entry['top'])
    return [{'text': ' '.join(entry['words']),
             'x': (entry['left'] + entry['right']) // 2,
             'y': (entry['top'] + entry['bottom']) // 2} for entry in ordered]


def read_version(path):
    text = screen_text(path, region=(1960, 985, 2280, 1080), psm=6, scale=4.0)
    match = re.search(r'(\d+\.\d+\.\d+)', text)
    return match.group(1) if match else None


def next_power_of_two(value):
    return 1 << (value - 1).bit_length()


class PreparedScreen:
    """One screen crop, its FFT and its integral images, reused by several refs."""

    def __init__(self, screen, region, maximum_template):
        left, top, right, bottom = region
        left = max(0, left)
        top = max(0, top)
        right = min(screen.shape[1], right)
        bottom = min(screen.shape[0], bottom)
        self.left = left
        self.top = top
        self.values = screen[top:bottom, left:right]
        self.height, self.width = self.values.shape
        self.fft_height = next_power_of_two(self.height + maximum_template[0])
        self.fft_width = next_power_of_two(self.width + maximum_template[1])
        self.fft = np.fft.rfft2(self.values, s=(self.fft_height, self.fft_width))
        integral = np.zeros((self.height + 1, self.width + 1), dtype=np.float64)
        integral[1:, 1:] = self.values.astype(np.float64).cumsum(0).cumsum(1)
        self.integral = integral
        square = np.zeros_like(integral)
        square[1:, 1:] = (self.values.astype(np.float64) ** 2).cumsum(0).cumsum(1)
        self.square = square

    def match(self, template):
        template_height, template_width = template.shape
        if template_height > self.height or template_width > self.width:
            return -2.0, 0, 0
        centered = template - template.mean()
        energy = float((centered.astype(np.float64) ** 2).sum())
        if energy <= 1e-6:
            return -2.0, 0, 0
        rows = self.height - template_height + 1
        columns = self.width - template_width + 1
        numerator = np.fft.irfft2(
            self.fft * np.conj(np.fft.rfft2(centered, s=(self.fft_height, self.fft_width))),
            s=(self.fft_height, self.fft_width))[:rows, :columns]
        local_sum = (self.integral[template_height:, template_width:]
                     - self.integral[:-template_height, template_width:]
                     - self.integral[template_height:, :-template_width]
                     + self.integral[:-template_height, :-template_width])
        local_square = (self.square[template_height:, template_width:]
                        - self.square[:-template_height, template_width:]
                        - self.square[template_height:, :-template_width]
                        + self.square[:-template_height, :-template_width])
        variance = np.clip(local_square - local_sum ** 2 / (template_height * template_width), 0.0, None)
        denominator = np.sqrt(variance * energy)
        # A flat patch has no stable normaliser; require at least two gray levels of spread.
        valid = (variance >= 4.0 * (template_height * template_width)) & (denominator > 1e-9)
        scores = np.divide(numerator, denominator, out=np.full_like(numerator, -1.0), where=valid)
        np.clip(scores, -1.0, 1.0, out=scores)
        index = int(np.argmax(scores))
        row, column = divmod(index, scores.shape[1])
        return float(scores[row, column]), column, row


class Match:
    def __init__(self, score=-2.0, x=0, y=0, width=0, height=0):
        self.score = score
        self.x = x
        self.y = y
        self.width = width
        self.height = height

    def found(self, threshold=REFERENCE_THRESHOLD):
        return self.score >= threshold

    def center(self):
        return self.x + self.width // 2, self.y + self.height // 2


class Matcher:
    def __init__(self, width):
        self.factor = width / DESIGN_WIDTH
        self.templates = {}

    def template(self, path, base_scale=1.0):
        key = (str(path), round(base_scale, 3))
        if key not in self.templates:
            with Image.open(path) as opened:
                image = opened.convert('L')
            scale = self.factor * base_scale
            if abs(scale - 1.0) > 0.01:
                image = image.resize((max(1, round(image.width * scale)),
                                      max(1, round(image.height * scale))), Image.LANCZOS)
            self.templates[key] = np.asarray(image, dtype=np.float32)
        return self.templates[key]

    def prepare(self, screen, region, maximum_template):
        return PreparedScreen(screen, scaled_box(region, screen.shape[1]), maximum_template)

    def find(self, prepared, path, base_scale=1.0, threshold=REFERENCE_THRESHOLD,
             scales=(1.0, 0.96, 1.04)):
        best = Match()
        for multiplier in scales:
            template = self.template(path, base_scale * multiplier)
            score, x, y = prepared.match(template)
            if score > best.score:
                best = Match(score, x + prepared.left, y + prepared.top,
                             template.shape[1], template.shape[0])
            if multiplier == 1.0 and score >= threshold:
                break
        return best


def tap(x, y):
    run_adb(['shell', 'input', 'tap', str(int(x)), str(int(y))], timeout=20)
    log(f'tap {int(x)},{int(y)}')


def swipe(x, y_from, y_to):
    run_adb(['shell', 'input', 'swipe', str(int(x)), str(int(y_from)), str(int(x)), str(int(y_to)), '400'],
            timeout=20)
    log(f'swipe {int(x)} {int(y_from)}->{int(y_to)}')


def app_pid():
    try:
        output = run_adb(['shell', 'pidof', PACKAGE], timeout=10).strip()
    except ShotError:
        return ''
    return output.split()[0] if output else ''


def tombstone_names():
    try:
        output = run_adb(['shell', 'ls', '/data/tombstones'], timeout=10)
    except ShotError:
        return set()
    return {line.strip() for line in output.splitlines() if line.strip() and not line.startswith('ls:')}


def crash_log():
    lines = []
    try:
        lines += run_adb(['logcat', '-d', '-v', 'brief', '-t', '300', '-s',
                          'DEBUG:V', 'libc:V', 'AndroidRuntime:V', 'cocos2d-x:V', 'Cocos2dx:V'],
                         timeout=30).splitlines()
    except ShotError:
        pass
    return '\n'.join(line for line in lines if not SECRET_LINE.search(line))


def write_crash(out, report, reason, work, tombstones_before):
    moment = datetime.now(timezone.utc).strftime('%Y%m%dT%H%M%SZ')
    new_tombstones = sorted(tombstone_names() - tombstones_before)
    note = {
        'reason': reason,
        'pid': app_pid(),
        'screen': str(work),
        'new_tombstones': new_tombstones,
        'logcat_filter': 'tags DEBUG/libc/AndroidRuntime/cocos2d-x, lines matching xydSDK/password/pwd/token dropped',
    }
    (out / f'crash-{moment}.json').write_text(json.dumps(note, indent=2) + '\n', encoding='utf-8')
    (out / f'crash-{moment}.log').write_text(crash_log() + '\n', encoding='utf-8')
    if work.is_file():
        shutil.copyfile(work, out / 'crash.png')
    report['crash'] = note
    log(f'crash: {reason}')


def tab_titles():
    path = REFS / 'tab_titles.json'
    if not path.is_file():
        return {}
    try:
        return json.loads(path.read_text(encoding='utf-8'))
    except (OSError, ValueError):
        return {}


def tab_asset(tab, out):
    cached = REFS / f'activity_{tab}.png'
    if cached.is_file() and cached.stat().st_size > 0:
        return cached
    target = out / f'.asset_{tab}.png'
    path = ACTIVITY_ASSET.format(package=PACKAGE, tab=tab)
    try:
        data = run_adb(['exec-out', 'cat', path], timeout=30, binary=True)
    except ShotError:
        return None
    if not data.startswith(b'\x89PNG'):
        return None
    target.write_bytes(data)
    return target


def tab_template(asset, out):
    target = out / f'.template_{asset.stem}.png'
    with Image.open(asset) as opened:
        image = opened.convert('L')
    image = image.crop((8, 8, min(208, image.width - 8), min(98, image.height - 8)))
    image.save(target)
    return target


def tab_title(tab, asset, out, titles):
    if tab in titles:
        return titles[tab]
    if asset is None or not TESSERACT:
        return ''
    with Image.open(asset) as opened:
        image = opened.convert('L')
    image = image.resize((image.width * 2, image.height * 2), Image.LANCZOS)
    temporary = out / '.ocr_asset.png'
    image.save(temporary)
    try:
        result = subprocess.run([TESSERACT, str(temporary), '-', '--psm', '6'],
                                capture_output=True, timeout=60)
    except (OSError, subprocess.SubprocessError):
        return ''
    return ' '.join(result.stdout.decode('utf-8', 'replace').split())


def words_of(text):
    return re.sub(r'[^a-z0-9 ]', ' ', text.lower()).split()


def title_words(text):
    return {word for word in words_of(text) if len(word) >= 4}


def matching_words(target, words):
    matches = 0
    for wanted in target:
        for word in words:
            if wanted == word or (len(word) >= 5 and (wanted.startswith(word) or word.startswith(wanted))):
                matches += 1
                break
    return matches


def select_tab(matcher, work, template, title):
    size = None
    target = title_words(title)
    for attempt in range(4):
        for _ in range(2):
            screen, size = take_screen(work)
            matcher = Matcher(size[0])
            left_column = matcher.prepare(screen, (0, 0, 720, 1080), (340, 180))
            found = matcher.find(left_column, template, base_scale=ICON_SCALE, threshold=0.80, scales=(1.0,))
            if found.found(0.80):
                return {'method': 'icon', 'score': round(found.score, 3),
                        'x': found.center()[0], 'y': found.center()[1]}
            time.sleep(0.7)
        if target:
            take_screen(work)
            best_line = None
            best_overlap = 0
            for line in screen_words(work, (0, 0, 560, 1080)):
                overlap = matching_words(target, words_of(line['text']))
                if overlap > best_overlap:
                    best_overlap = overlap
                    best_line = line
            if best_line is not None and best_overlap >= min(2, len(target)):
                return {'method': 'ocr', 'score': None, 'x': best_line['x'], 'y': best_line['y']}
        if attempt < 3:
            swipe(size[0] * 0.15, size[1] * 0.75, size[1] * 0.35)
            time.sleep(1.0)
    return None


def wait_for_tab_ready(work, tombstones_before):
    deadline = time.monotonic() + READY_TIMEOUT
    previous = None
    stable_since = None
    loading_seen = False
    checks = 0
    while time.monotonic() < deadline:
        if not app_pid():
            raise CrashDetected('the game process disappeared while the tab was loading')
        checks += 1
        if checks % 3 == 0 and tombstone_names() - tombstones_before:
            raise CrashDetected('a new native tombstone appeared while the tab was loading')
        screen, size = take_screen(work)
        loading = False
        if TESSERACT:
            loading = 'loading' in screen_text(work, psm=11).lower()
        if loading:
            loading_seen = True
            stable_since = None
        page = screen[:, round(size[0] * 0.27):]
        if previous is not None and not loading:
            difference = float(np.abs(page - previous).mean())
            if difference < STABLE_DIFFERENCE:
                if stable_since is None:
                    stable_since = time.monotonic()
                elif time.monotonic() - stable_since >= STABLE_SECONDS:
                    return loading_seen, True
            else:
                stable_since = None
        previous = page
        time.sleep(1.0)
    return loading_seen, False


def open_activity(matcher, work, out):
    screen, size = take_screen(work)
    matcher = Matcher(size[0])
    button_area = matcher.prepare(screen, (0, 100, 720, 540), (300, 100))
    lobby = matcher.find(button_area, REFS / 'lobby_activity.png', threshold=0.80)
    if not lobby.found(0.80):
        raise ShotError('lost the lobby before the Activity button was found')
    tap(*lobby.center())
    deadline = time.monotonic() + 20
    while time.monotonic() < deadline:
        time.sleep(1.0)
        screen, size = take_screen(work)
        matcher = Matcher(size[0])
        header_area = matcher.prepare(screen, (100, 0, 1000, 120), (800, 100))
        header = matcher.find(header_area, REFS / 'activity_header.png', threshold=0.80)
        if header.found(0.80):
            shutil.copyfile(work, out / 'activities.png')
            return matcher
    raise ShotError('the Activity window did not open within 20s')


def boot_to_lobby(matcher, arguments, work, out):
    deadline = time.monotonic() + arguments.boot_timeout
    version = None
    taps = 0
    dialog_retries = 0
    while time.monotonic() < deadline:
        screen, size = take_screen(work)
        matcher = Matcher(size[0])
        button_area = matcher.prepare(screen, (0, 100, 720, 540), (300, 100))
        center_area = matcher.prepare(screen, (600, 200, 1800, 1000), (560, 140))
        lobby = matcher.find(button_area, REFS / 'lobby_activity.png', threshold=0.80)
        if lobby.found(0.80):
            return version, matcher
        load_dialog = matcher.find(center_area, REFS / 'load_yes.png', threshold=0.80) if not arguments.no_update_wait \
            else matcher.find(center_area, REFS / 'load_no.png', threshold=0.80)
        if load_dialog.found(0.80):
            if taps >= TAP_LIMIT:
                raise ShotError('the client keeps asking to load game files')
            tap(*load_dialog.center())
            taps += 1
            time.sleep(1.5)
            continue
        title = matcher.find(center_area, REFS / 'title_start.png', threshold=0.75)
        if title.found(0.75):
            if version is None:
                version = read_version(work)
                if version:
                    log(f'release version {version}')
            if taps >= TAP_LIMIT:
                raise ShotError('the title screen never advanced')
            # The text node itself swallows touches; the art just above it starts the game.
            tap(title.center()[0], title.y - round(40 * matcher.factor))
            taps += 1
            time.sleep(3.5)
            continue
        retry = matcher.find(center_area, REFS / 'retry.png', threshold=0.80)
        if retry.found(0.80):
            dialog_retries += 1
            if dialog_retries > 6:
                raise ShotError('the client keeps failing to load game files (Failed to load / Retry)')
            tap(*retry.center())
            time.sleep(2.0)
            continue
        confirm = matcher.find(center_area, REFS / 'tip_confirm.png', threshold=0.82)
        text = screen_text(work, psm=6).lower() if TESSERACT else ''
        if confirm.found(0.82):
            if 'login failed' in text or 'unstable network' in text:
                dialog_retries += 1
                if dialog_retries > 6:
                    raise ShotError('the client keeps failing to log in: ' + ' '.join(text.split())[:160])
                tap(*confirm.center())
                time.sleep(1.5)
                continue
        if 'password' in text or 'account' in text:
            raise LoginRequired('a login form is on screen; the emulator has no saved login')
        if 'has stopped' in text or 'keeps stopping' in text:
            raise ShotError('Android reports that the game has stopped')
        time.sleep(0.5)
    raise ShotError(f'the lobby did not appear within {arguments.boot_timeout:.0f}s; last screenshot {work}')


def run(arguments):
    if arguments.out:
        out = arguments.out.resolve()
    else:
        out = ROOT / 'tmp' / 'asset_shots' / datetime.now().strftime('%Y%m%d-%H%M%S')
    out.mkdir(parents=True, exist_ok=True)
    work = out / 'last.png'
    report = {
        'started_at': datetime.now(timezone.utc).isoformat(timespec='seconds'),
        'device': {'serial': SERIAL, 'wm_size': ''},
        'release_version': None,
        'emulator': None,
        'activities': None,
        'tabs': [],
        'crash': None,
        'login_required': False,
        'error': None,
        'exit_code': 0,
    }
    code = 0
    emulator_started = False
    matcher = None
    tombstones_before = set()
    try:
        if device_present():
            log(f'reusing the running {SERIAL}')
            report['emulator'] = 'reused'
        else:
            log('booting gxb30 headless')
            start_emulator(out / 'emulator.log')
            emulator_started = True
            report['emulator'] = 'booted'
        report['device']['wm_size'] = run_adb(['shell', 'wm', 'size'], timeout=10).replace('Physical size:', '').strip()
        tombstones_before = tombstone_names()
        component = resolve_component()
        log(f'starting {component}')
        run_adb(['shell', 'am', 'force-stop', PACKAGE], timeout=20)
        run_adb(['shell', 'am', 'start', '-n', component], timeout=30)
        started = time.monotonic()
        version, matcher = boot_to_lobby(matcher, arguments, work, out)
        report['release_version'] = version
        report['timings'] = {'lobby_seconds': round(time.monotonic() - started, 1)}
        log('lobby reached')
        if not app_pid():
            raise CrashDetected('the game process is gone after the lobby appeared')
        matcher = open_activity(matcher, work, out)
        report['activities'] = str(out / 'activities.png')
        log(f'activities saved: {out / "activities.png"}')
        titles = tab_titles()
        for tab in arguments.tabs:
            entry = {'id': tab, 'found': False, 'method': None, 'screenshot': None,
                     'loading_text_seen': False, 'loading_stuck': False, 'stable': None}
            report['tabs'].append(entry)
            tab_started = time.monotonic()
            asset = tab_asset(tab, out)
            title = tab_title(tab, asset, out, titles)
            entry['title'] = title
            if asset is None:
                entry['reason'] = f'no icon asset for tab {tab} in the device res tree or emulator_refs'
                log(entry['reason'])
                code = 1
                continue
            try:
                template = tab_template(asset, out)
            except OSError as error:
                entry['reason'] = f'icon asset is not readable: {error}'
                log(f'tab {tab}: {entry["reason"]}')
                code = 1
                continue
            position = select_tab(matcher, work, template, title)
            if position is None:
                entry['reason'] = 'tab icon and title were not found, even after scrolling'
                log(f'tab {tab}: {entry["reason"]}')
                code = 1
                continue
            entry.update(found=True, method=position['method'], score=position['score'], position=[position['x'], position['y']])
            log(f'tab {tab}: found by {position["method"]} at {position["x"]},{position["y"]}')
            tap(position['x'], position['y'])
            time.sleep(1.0)
            loading_seen, stable = wait_for_tab_ready(work, tombstones_before)
            screenshot = out / f'tab_{tab}.png'
            shutil.copyfile(work, screenshot)
            entry.update(screenshot=str(screenshot), loading_text_seen=loading_seen,
                         loading_stuck=bool(loading_seen and not stable), stable=stable)
            entry['seconds'] = round(time.monotonic() - tab_started, 1)
            log(f'tab {tab}: saved {screenshot} (loading seen {loading_seen}, stable {stable})')
        failures = sum(1 for tab in report['tabs'] if not tab['found'])
        if failures:
            report['error'] = f'{failures} requested tab(s) were not photographed'
            code = 1
    except LoginRequired as error:
        report['login_required'] = True
        report['error'] = str(error)
        if work.is_file():
            shutil.copyfile(work, out / 'login_required.png')
        log(f'LOGIN_REQUIRED: {error}')
        code = 2
    except CrashDetected as error:
        write_crash(out, report, error.reason, work, tombstones_before)
        report['error'] = str(error)
        log(f'crash: {error}')
        code = 1
    except ShotError as error:
        report['error'] = str(error)
        log(f'error: {error}')
        code = 1
    finally:
        report['exit_code'] = code
        report['finished_at'] = datetime.now(timezone.utc).isoformat(timespec='seconds')
        report.setdefault('timings', {})['total_seconds'] = round(time.monotonic() - START, 1)
        (out / 'SHOTS.json').write_text(json.dumps(report, indent=2) + '\n', encoding='utf-8')
        if emulator_started and not arguments.keep:
            log('stopping the emulator this run booted')
            stop_emulator()
        log(f'report: {out / "SHOTS.json"}')
    return code


def main():
    parser = argparse.ArgumentParser(
        description='Take real-client activity screenshots from the gxb30 emulator.')
    parser.add_argument('--tab', action='append', default=[], metavar='ID',
                        help='activity id to photograph (repeatable), for example --tab 1002 --tab 1021')
    parser.add_argument('--out', type=Path, help='output directory (default tmp/asset_shots/<timestamp>)')
    parser.add_argument('--no-update-wait', action='store_true',
                        help='answer No to the Load game file dialog instead of loading the update')
    parser.add_argument('--keep', action='store_true', help='keep the emulator when this run booted it')
    parser.add_argument('--boot-timeout', type=float, default=BOOT_TIMEOUT,
                        help=f'seconds to wait for the lobby (default {BOOT_TIMEOUT:.0f})')
    arguments = parser.parse_args()
    arguments.tabs = [str(tab) for tab in arguments.tab]
    try:
        return run(arguments)
    except KeyboardInterrupt:
        return 130


if __name__ == '__main__':
    sys.exit(main())
