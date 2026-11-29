#!/usr/bin/env python3
"""Tests for asset_emulator_shot.py, driven by a fake adb and fake emulator."""

import json
import os
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

from PIL import Image, ImageDraw, ImageFont

HERE = Path(__file__).resolve().parent
TOOL = HERE / 'asset_emulator_shot.py'
REFS = HERE / 'emulator_refs'
PYTHON = sys.executable
WIDTH, HEIGHT = 2280, 1080
FONT = '/usr/share/fonts/google-noto/NotoSans-Regular.ttf'

FAKE_ADB = r'''#!/usr/bin/env python3
import json
import os
import sys
from pathlib import Path

directory = Path(os.environ['FAKE_ADB_STATE'])
scenario = json.loads((directory / 'scenario.json').read_text())
state_path = directory / 'state.json'
state = json.loads(state_path.read_text())


def save():
    state_path.write_text(json.dumps(state))


arguments = sys.argv[1:]
if len(arguments) >= 2 and arguments[0] == '-s':
    if arguments[1] != 'emulator-5554':
        sys.stderr.write('wrong serial\n')
        sys.exit(1)
    arguments = arguments[2:]
if not arguments:
    sys.stderr.write('no command\n')
    sys.exit(1)

command = arguments[0]

if command == 'devices':
    print('List of devices attached')
    if state.get('present', scenario.get('present', True)):
        print('emulator-5554\tdevice')
    sys.exit(0)

if command in ('start-server', 'wait-for-device'):
    sys.exit(0)

if command == 'emu' and arguments[1:] == ['kill']:
    state['present'] = False
    state['killed'] = True
    save()
    print('OK')
    sys.exit(0)

if command == 'logcat':
    for line in scenario.get('logcat', []):
        print(line)
    sys.exit(0)

if command == 'exec-out':
    if arguments[1] == 'screencap':
        screen = state['screen']
        captures = state.setdefault('captures', {})
        captures[screen] = captures.get(screen, 0) + 1
        for rule in scenario.get('capture_transitions', []):
            if rule['screen'] == screen and captures[screen] >= rule.get('after', 1):
                state['screen'] = rule['next']
                captures[rule['next']] = 0
                break
        save()
        sys.stdout.buffer.write(Path(scenario['screens'][screen]).read_bytes())
        sys.exit(0)
    if arguments[1] == 'cat':
        asset = scenario.get('assets', {}).get(arguments[2])
        if asset is None:
            sys.stderr.write('no such file\n')
            sys.exit(1)
        sys.stdout.buffer.write(Path(asset).read_bytes())
        sys.exit(0)
    sys.stderr.write('unsupported exec-out\n')
    sys.exit(1)

if command == 'shell':
    subcommand = arguments[1]
    if subcommand == 'getprop':
        print('1')
        sys.exit(0)
    if subcommand == 'wm':
        print('Physical size: 1080x2280')
        sys.exit(0)
    if subcommand == 'pidof':
        print('' if state.get('crashed') else scenario.get('pid', '4242'))
        sys.exit(0)
    if subcommand == 'cmd':
        print('com.carolgames.gxb/org.cocos2dx.lua.AppActivity')
        sys.exit(0)
    if subcommand == 'am':
        state['screen'] = scenario['start_screen']
        state['crashed'] = False
        save()
        print('Starting: Intent { cmp=com.carolgames.gxb/org.cocos2dx.lua.AppActivity }')
        sys.exit(0)
    if subcommand == 'input':
        if arguments[2] == 'tap':
            x, y = int(arguments[3]), int(arguments[4])
            state.setdefault('taps', []).append([x, y])
            for rule in scenario.get('transitions', []):
                if rule['screen'] != state['screen']:
                    continue
                rect = rule.get('rect')
                if rect and not (rect[0] <= x <= rect[2] and rect[1] <= y <= rect[3]):
                    continue
                state['screen'] = rule['next']
                if rule.get('crashed'):
                    state['crashed'] = True
                break
            save()
            sys.exit(0)
        if arguments[2] == 'swipe':
            state.setdefault('swipes', []).append(arguments[3:])
            save()
            sys.exit(0)
    if subcommand == 'ls':
        names = scenario.get('crashed_tombstones', []) if state.get('crashed') else scenario.get('tombstones', [])
        for name in names:
            print(name)
        sys.exit(0)
    sys.stderr.write('unsupported shell command\n')
    sys.exit(1)

sys.stderr.write('unsupported command\n')
sys.exit(1)
'''

FAKE_EMULATOR = '''#!/bin/sh
python3 - "$FAKE_ADB_STATE" <<'PY'
import json, sys
from pathlib import Path
path = Path(sys.argv[1]) / 'state.json'
data = json.loads(path.read_text())
data['present'] = True
path.write_text(json.dumps(data))
PY
sleep 3
'''


def blank():
    return Image.new('RGB', (WIDTH, HEIGHT), (16, 16, 24))


def paste(canvas, name, position, scale=1.0):
    image = Image.open(REFS / name).convert('RGBA')
    if abs(scale - 1.0) > 0.001:
        image = image.resize((round(image.width * scale), round(image.height * scale)), Image.LANCZOS)
    canvas.paste(image, position, image)


def write_text_image(path, lines, size=72, position=(700, 380)):
    canvas = blank()
    draw = ImageDraw.Draw(canvas)
    font = ImageFont.truetype(FONT, size)
    x, y = position
    for line in lines:
        draw.text((x, y), line, fill=(230, 230, 230), font=font)
        y += size + 20
    canvas.save(path)


class AssetEmulatorShotTest(unittest.TestCase):
    def setUp(self):
        self.directory = Path(tempfile.mkdtemp(prefix='t0028-shot-'))
        self.addCleanup(shutil.rmtree, self.directory, ignore_errors=True)
        self.output = self.directory / 'shots'
        self.adb = self.directory / 'adb'
        self.adb.write_text(FAKE_ADB, encoding='utf-8')
        self.adb.chmod(0o755)
        self.emulator = self.directory / 'emulator'
        self.emulator.write_text(FAKE_EMULATOR, encoding='utf-8')
        self.emulator.chmod(0o755)
        self.screens = {}
        self.build_screens()

    def build_screens(self):
        title = blank()
        paste(title, 'title_start.png', (890, 740))
        paste(title, 'title_version.png', (1960, 985))
        self.save_screen('title', title)

        lobby = blank()
        paste(lobby, 'lobby_activity.png', (140, 235))
        self.save_screen('lobby', lobby)

        activity = blank()
        paste(activity, 'activity_header.png', (150, 0))
        for tab, top in (('1002', 467), ('1021', 679)):
            paste(activity, f'activity_{tab}.png', (179, top), scale=1.5)
        self.save_screen('activity', activity)
        self.save_screen('page_1002', activity.copy())
        self.save_screen('page_1021', activity.copy())

        for tab in ('1002', '1021'):
            loading = activity.copy()
            draw = ImageDraw.Draw(loading)
            draw.rectangle((1150, 160, 2200, 300), fill=(10, 10, 18))
            draw.text((1180, 180), 'Loading 0%', fill=(240, 240, 240),
                      font=ImageFont.truetype(FONT, 80))
            self.save_screen(f'loading_{tab}', loading)

        load = blank()
        paste(load, 'load_yes.png', (1150, 610))
        paste(load, 'load_no.png', (840, 610))
        self.save_screen('load', load)

        retry = blank()
        paste(retry, 'retry.png', (990, 600))
        draw = ImageDraw.Draw(retry)
        draw.text((820, 460), 'Failed to load', fill=(230, 230, 230),
                  font=ImageFont.truetype(FONT, 44))
        self.save_screen('retry', retry)

        text_activity = blank()
        paste(text_activity, 'activity_header.png', (150, 0))
        draw = ImageDraw.Draw(text_activity)
        draw.text((170, 490), 'Daily Recharge', fill=(235, 235, 235),
                  font=ImageFont.truetype(FONT, 60))
        self.save_screen('text_activity', text_activity)

        login = self.directory / 'login.png'
        write_text_image(login, ['Account', 'Password', 'Login'])
        self.screens['login'] = login

        unknown = self.directory / 'unknown.png'
        write_text_image(unknown, ['Please wait'], position=(900, 500))
        self.screens['unknown'] = unknown

    def save_screen(self, name, image):
        path = self.directory / f'{name}.png'
        image.save(path)
        self.screens[name] = path

    def scenario(self, screens, transitions=(), capture_transitions=(), present=True,
                 start='title', logcat=(), crashed_tombstones=()):
        data = {
            'present': present,
            'pid': '4242',
            'start_screen': start,
            'screens': {name: str(path) for name, path in screens.items()},
            'transitions': list(transitions),
            'capture_transitions': list(capture_transitions),
            'logcat': list(logcat),
            'tombstones': [],
            'crashed_tombstones': list(crashed_tombstones),
        }
        (self.directory / 'scenario.json').write_text(json.dumps(data), encoding='utf-8')
        (self.directory / 'state.json').write_text(
            json.dumps({'screen': start, 'present': present, 'crashed': False}), encoding='utf-8')

    def run_tool(self, *arguments, timeout=180):
        environment = dict(os.environ)
        environment['ASSET_SHOT_ADB'] = str(self.adb)
        environment['ASSET_SHOT_EMULATOR'] = str(self.emulator)
        environment['FAKE_ADB_STATE'] = str(self.directory)
        return subprocess.run(
            [PYTHON, '-B', str(TOOL), '--out', str(self.output), *arguments],
            capture_output=True, text=True, timeout=timeout, env=environment)

    def report(self):
        return json.loads((self.output / 'SHOTS.json').read_text(encoding='utf-8'))

    def state(self):
        return json.loads((self.directory / 'state.json').read_text(encoding='utf-8'))

    def success_screens(self):
        return {name: self.screens[name] for name in
                ('title', 'lobby', 'activity', 'loading_1002', 'page_1002', 'loading_1021', 'page_1021')}

    def success_scenario(self, present=True, crash_on_first_tab=False, logcat=(), crashed_tombstones=()):
        self.scenario(
            self.success_screens(),
            transitions=[
                {'screen': 'title', 'next': 'lobby'},
                {'screen': 'lobby', 'next': 'activity'},
                {'screen': 'activity', 'rect': [170, 440, 540, 640], 'next': 'loading_1002',
                 'crashed': crash_on_first_tab},
                {'screen': 'page_1002', 'rect': [170, 650, 540, 880], 'next': 'loading_1021'},
            ],
            capture_transitions=[
                {'screen': 'loading_1002', 'after': 1, 'next': 'page_1002'},
                {'screen': 'loading_1021', 'after': 1, 'next': 'page_1021'},
            ],
            present=present, logcat=logcat, crashed_tombstones=crashed_tombstones)

    def test_reuses_running_emulator_and_shoots_tabs(self):
        self.success_scenario()
        result = self.run_tool('--tab', '1002', '--tab', '1021')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        report = self.report()
        self.assertEqual(report['emulator'], 'reused')
        self.assertEqual(report['release_version'], '1.631.56')
        self.assertEqual(len(report['tabs']), 2)
        for tab in report['tabs']:
            self.assertTrue(tab['found'], tab)
            self.assertEqual(tab['method'], 'icon')
            self.assertTrue(Path(tab['screenshot']).is_file())
        self.assertTrue((self.output / 'activities.png').is_file())
        self.assertTrue(report['tabs'][0]['loading_text_seen'])
        self.assertFalse(report['tabs'][0]['loading_stuck'])
        self.assertIsNone(report['crash'])
        self.assertFalse(self.state().get('killed'))
        self.assertFalse((self.output / 'emulator.log').exists())
        page = Image.open(self.screens['page_1021']).convert('RGB').tobytes()
        shot = Image.open(self.output / 'tab_1021.png').convert('RGB').tobytes()
        self.assertEqual(page, shot)

    def test_boots_and_stops_the_emulator_it_started(self):
        self.success_scenario(present=False)
        result = self.run_tool('--tab', '1002')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertTrue(self.state().get('killed'))
        self.assertTrue((self.output / 'emulator.log').is_file())
        self.assertEqual(self.report()['emulator'], 'booted')

    def test_keeps_the_emulator_with_keep(self):
        self.success_scenario(present=False)
        result = self.run_tool('--tab', '1002', '--keep')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertFalse(self.state().get('killed'))

    def test_login_form_returns_login_required(self):
        self.scenario({'login': self.screens['login']}, start='login')
        result = self.run_tool('--tab', '1002', '--boot-timeout', '60')
        self.assertEqual(result.returncode, 2, result.stdout + result.stderr)
        self.assertTrue(self.report()['login_required'])
        self.assertTrue((self.output / 'login_required.png').is_file())

    def test_timeout_saves_the_last_screenshot(self):
        self.scenario({'unknown': self.screens['unknown']}, start='unknown')
        result = self.run_tool('--tab', '1002', '--boot-timeout', '3')
        self.assertEqual(result.returncode, 1)
        report = self.report()
        self.assertIn('lobby did not appear', report['error'])
        self.assertTrue((self.output / 'last.png').is_file())

    def test_crash_writes_a_filtered_note(self):
        self.success_scenario(
            crash_on_first_tab=True,
            logcat=[
                '11-29 03:00:00.000  4242  4242 D DEBUG   : native crash at 0x0',
                '11-29 03:00:00.000  4242  4242 I xydSDK  : login password=secret123 token=abc',
                '11-29 03:00:00.001  4242  4242 E AndroidRuntime: FATAL EXCEPTION: main',
            ],
            crashed_tombstones=['tombstone_00  2026-11-29 03:00:00'])
        result = self.run_tool('--tab', '1002')
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        report = self.report()
        self.assertIsNotNone(report['crash'])
        self.assertIn('disappeared', report['crash']['reason'])
        self.assertEqual(report['crash']['new_tombstones'], ['tombstone_00  2026-11-29 03:00:00'])
        notes = list(self.output.glob('crash-*.log'))
        self.assertEqual(len(notes), 1)
        text = notes[0].read_text(encoding='utf-8')
        self.assertIn('native crash', text)
        self.assertIn('FATAL EXCEPTION', text)
        self.assertNotIn('secret123', text)
        self.assertNotIn('xydSDK', text)
        self.assertTrue((self.output / 'crash.png').is_file())

    def test_no_update_wait_answers_no(self):
        self.scenario(
            {'load': self.screens['load'], 'title': self.screens['title'],
             'lobby': self.screens['lobby'], 'activity': self.screens['activity']},
            transitions=[
                {'screen': 'load', 'rect': [800, 600, 1100, 720], 'next': 'title'},
                {'screen': 'title', 'next': 'lobby'},
                {'screen': 'lobby', 'next': 'activity'},
            ],
            start='load')
        result = self.run_tool('--no-update-wait', '--boot-timeout', '60')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        taps = self.state().get('taps', [])
        self.assertTrue(any(800 <= x <= 1100 and 600 <= y <= 720 for x, y in taps), taps)

    def test_failed_to_load_dialog_is_retried(self):
        self.scenario(
            {'retry': self.screens['retry'], 'title': self.screens['title'],
             'lobby': self.screens['lobby'], 'activity': self.screens['activity']},
            transitions=[
                {'screen': 'retry', 'rect': [980, 580, 1280, 720], 'next': 'title'},
                {'screen': 'title', 'next': 'lobby'},
                {'screen': 'lobby', 'next': 'activity'},
            ],
            start='retry')
        result = self.run_tool('--boot-timeout', '60')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        taps = self.state().get('taps', [])
        self.assertTrue(any(980 <= x <= 1280 and 580 <= y <= 720 for x, y in taps), taps)

    def test_ocr_fallback_finds_a_row_without_the_icon(self):
        self.scenario(
            {'title': self.screens['title'], 'lobby': self.screens['lobby'],
             'text_activity': self.screens['text_activity'], 'page_1002': self.screens['page_1002']},
            transitions=[
                {'screen': 'title', 'next': 'lobby'},
                {'screen': 'lobby', 'next': 'text_activity'},
                {'screen': 'text_activity', 'rect': [150, 430, 600, 640], 'next': 'page_1002'},
            ])
        result = self.run_tool('--tab', '1002')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        report = self.report()
        self.assertTrue(report['tabs'][0]['found'], report['tabs'][0])
        self.assertEqual(report['tabs'][0]['method'], 'ocr')

    def test_missing_tab_asset_is_reported(self):
        self.success_scenario()
        result = self.run_tool('--tab', '9999')
        self.assertEqual(result.returncode, 1)
        report = self.report()
        self.assertEqual(len(report['tabs']), 1)
        self.assertFalse(report['tabs'][0]['found'])
        self.assertIn('no icon asset', report['tabs'][0]['reason'])


if __name__ == '__main__':
    unittest.main()
