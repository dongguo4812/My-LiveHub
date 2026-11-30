# -*- coding: utf-8 -*-
"""lol_hex_display：F1 自由区域截图 + 本地 OCR + 海克斯强化卡片展示。Python 3.10+"""
from __future__ import annotations
import argparse, ctypes, subprocess, hashlib, heapq, io, json, logging, os, re, shutil, sys, threading, time , atexit, queue, stat
from logging.handlers import QueueHandler, QueueListener
from collections import OrderedDict
from datetime import date, datetime
from pathlib import Path
from urllib.parse import quote
from bar_integration import register_bar_routes

import requests
from flask import Flask, jsonify, render_template, request, send_from_directory
from PIL import Image, ImageTk

ROOT = Path(sys.executable).resolve().parent if getattr(sys, 'frozen', False) else Path(__file__).resolve().parent
DATA = ROOT / 'data'; ICON_DIR = DATA / 'hex_icons'; SHOTS = ROOT / 'screenshots'; LOG_DIR = ROOT / 'logs'
_config_parser = argparse.ArgumentParser(add_help=False)
_config_parser.add_argument("--config", type=Path)
_config_parser.add_argument("--manager-token", default="")
_config_args, _ = _config_parser.parse_known_args()
CONFIG_PATH = (_config_args.config.resolve() if _config_args.config else ROOT / "config.json")
# Explicit argv survives the ShellExecuteW UAC relaunch. Keep the environment
# fallback for compatibility with older My-LiveHub launchers.
MANAGER_TOKEN = (
    str(_config_args.manager_token or os.environ.get("LOL_HEX_MANAGER_TOKEN", "")).strip()
)
ASSET_CACHE = DATA / 'hex_assets.json'; STATE_PATH = DATA / 'state.json'; ICON_SOURCE_PATH = DATA / 'hex_icon_sources.json'
AUGMENTS_URL = 'https://game.gtimg.cn/images/lol/act/img/js/kiwi/kiwi_augments.json'
CDRAGON_AUGMENTS_URL = ('https://raw.communitydragon.org/latest/plugins/rcp-be-lol-game-data/'
                         'global/zh_cn/v1/cherry-augments.json')
# 日志配置与主项目 config/default/local/logging.json 保持一致。
def _load_logging_settings():
    settings = {"retention_days": 14, "debug": False}
    try:
        project_root = CONFIG_PATH.parent.parent.parent
        default_path = project_root / "config" / "default" / "logging.json"
        local_path = project_root / "config" / "local" / "logging.json"
        for path in (default_path, local_path):
            if path.is_file():
                payload = json.loads(path.read_text(encoding="utf-8-sig"))
                if isinstance(payload, dict):
                    settings.update(payload)

        # app.json is the source of truth for the main application's log retention.
        app_config_path = CONFIG_PATH.parent / "app.json"
        if app_config_path.is_file():
            app_config = json.loads(app_config_path.read_text(encoding="utf-8-sig"))
            logging_config = app_config.get("logging", {}) if isinstance(app_config, dict) else {}
            if isinstance(logging_config, dict):
                settings["retention_days"] = logging_config.get("retention_days", settings["retention_days"])
    except (OSError, json.JSONDecodeError, TypeError):
        pass
    return settings


log = logging.getLogger("lol_hex_display")
LOG_LEVEL = logging.INFO
LOG_RETENTION_DAYS = 14
log_listener = None
file_handler = None
_log_stop_lock = threading.Lock()
_log_stop_started = False


def initialize_runtime_resources():
    """单实例锁取得后再创建目录、配置日志并加载/迁移本地数据。"""
    global LOG_LEVEL, LOG_RETENTION_DAYS, log_listener, file_handler
    global assets, state

    for path in (DATA, ICON_DIR, SHOTS, LOG_DIR):
        path.mkdir(parents=True, exist_ok=True)

    settings = _load_logging_settings()
    LOG_LEVEL = logging.DEBUG if settings.get("debug") is True else logging.INFO
    try:
        configured_retention = int(settings.get("retention_days", 14))
        LOG_RETENTION_DAYS = 14 if configured_retention == 0 else max(1, min(365, configured_retention))
    except (TypeError, ValueError):
        LOG_RETENTION_DAYS = 14

    cleanup_old_logs()
    log_queue = queue.SimpleQueue()
    file_handler = DailyFileHandler(LOG_DIR)
    file_handler.setLevel(LOG_LEVEL)
    formatter = logging.Formatter(
        "%(asctime)s [%(levelname)s] [%(name)s] %(message)s",
        datefmt="%Y-%m-%d %H:%M:%S",
    )
    file_handler.setFormatter(formatter)
    log_listener = QueueListener(log_queue, file_handler, respect_handler_level=True)

    root_logger = logging.getLogger()
    root_logger.setLevel(LOG_LEVEL)
    for handler in root_logger.handlers[:]:
        root_logger.removeHandler(handler)
        try:
            handler.close()
        except Exception:
            pass

    queue_handler = QueueHandler(log_queue)
    queue_handler.setLevel(LOG_LEVEL)
    queue_handler.addFilter(SecretRedactionFilter())
    root_logger.addHandler(queue_handler)
    log_listener.start()

    assets = read_json(ASSET_CACHE, {})
    if not isinstance(assets, dict):
        assets = {}
    state = read_json(STATE_PATH, {'cards': [], 'updated_at': 0})
    state_changed = False
    if not isinstance(state, dict) or not isinstance(state.get('cards'), list):
        state = {'cards': [], 'updated_at': 0}
        state_changed = True
    else:
        valid_cards = [card for card in state['cards'] if isinstance(card, dict)]
        if len(valid_cards) != len(state['cards']):
            state['cards'] = valid_cards
            state_changed = True
    if state.get('display_order_version') != 2:
        state['cards'].reverse()
        state['display_order_version'] = 2
        state_changed = True
    if state_changed:
        state['updated_at'] = time.time()
        atomic_json(STATE_PATH, state)

def cleanup_old_logs():
    """按主项目的 retention_days 规则清理日期日志；0 表示不自动清理。"""
    if LOG_RETENTION_DAYS <= 0:
        return
    from datetime import timedelta

    cutoff = datetime.now().date() - timedelta(days=LOG_RETENTION_DAYS - 1)
    for path in LOG_DIR.glob("*.log"):
        match = re.fullmatch(
            r"(?:app_|thread_dump_)?(\d{4}-\d{2}-\d{2})",
            path.stem,
        )
        if not match:
            continue
        try:
            file_date = datetime.strptime(match.group(1), "%Y-%m-%d").date()
            if file_date < cutoff:
                path.unlink()
        except (ValueError, OSError):
            continue


class DailyFileHandler(logging.Handler):
    """与主项目一致，每天写入独立的 YYYY-MM-DD.log 文件。"""

    def __init__(self, directory: Path):
        super().__init__()
        self.directory = directory
        self.directory.mkdir(parents=True, exist_ok=True)
        self._current_date = date.today()
        self._stream = None
        self._open_stream()

    def _open_stream(self):
        if self._stream:
            self._stream.close()
        path = self.directory / f"{self._current_date.isoformat()}.log"
        self._stream = path.open("a", encoding="utf-8", buffering=1)

    def emit(self, record):
        try:
            today = date.today()
            if today != self._current_date:
                self._current_date = today
                self._open_stream()
            self._stream.write(self.format(record) + "\n")
        except Exception:
            self.handleError(record)

    def close(self):
        try:
            if self._stream:
                self._stream.close()
                self._stream = None
        finally:
            super().close()


class SecretRedactionFilter(logging.Filter):
    """与主项目一致，对常见凭据字段进行日志脱敏。"""

    _secret_pattern = re.compile(
        r"(?i)(SESSDATA|bili_jct|buvid3|buvid4|ac_time_value|DedeUserID|cookie|password|passwd|token|authorization|api[_-]?key|access[_-]?token|refresh[_-]?token)(\s*[:=]\s*)([\"']?)([^\s,;}\"']+)"
    )
    _header_pattern = re.compile(
        r"(?i)((?:Cookie|Authorization)\s*:\s*)([^\r\n]+)"
    )

    def filter(self, record):
        try:
            message = record.getMessage()
            message = self._secret_pattern.sub(
                lambda match: match.group(1) + match.group(2) + "***",
                message,
            )
            message = self._header_pattern.sub(
                lambda match: match.group(1) + "***",
                message,
            )
            record.msg = message
            record.args = ()
            if record.exc_info:
                formatted = logging.Formatter().formatException(record.exc_info)
                record.exc_text = self._secret_pattern.sub(
                    lambda match: match.group(1) + match.group(2) + "***",
                    formatted,
                )
                record.exc_info = None
        except Exception:
            record.msg = "[log message redacted]"
            record.args = ()
        return True


# 程序退出时有限等待日志监听线程；磁盘写入卡住时不拖延主程序退出。
def stop_async_logging(timeout=0.2):
    global _log_stop_started

    with _log_stop_lock:
        if _log_stop_started:
            return
        _log_stop_started = True

    listener = log_listener
    if listener is None:
        return

    thread = getattr(listener, "_thread", None)
    if thread is None:
        return

    try:
        # QueueListener.stop() 会无限期 join；这里保留哨兵和队列排空行为，
        # 但只等待有限时间。监听线程本身是守护线程，超时不阻止进程退出。
        listener.enqueue_sentinel()
        thread.join(timeout=max(0.0, float(timeout)))
        if thread.is_alive():
            return
        listener._thread = None
    except Exception:
        pass


atexit.register(stop_async_logging)


DEFAULT_CONFIG = {
    'screenshot_dir': 'screenshots/inbox',
    'host': '127.0.0.1',
    'port': 8767,
    'scan_interval': 1,
    'asset_check_interval': 3600,
    'version_check_interval': 3600,
    'gameflow_check_interval': 10,
    'ocr_intra_op_num_threads': 2,
    'ocr_inter_op_num_threads': 1,
    'lol_client_path': r'D:\WeGameApps\英雄联盟（含经典模式）',
}
ADMIN_LAUNCH_RESULT = "not_requested"


def check_admin_privileges():
    """确保源码版和打包版均通过 UAC 以管理员权限运行。

    ADMIN_LAUNCH_RESULT 区分正常提权交接、用户取消和真正的启动错误，
    供 My-LiveHub 在启动阶段立即回报结果，而不是等待健康检查超时。
    """
    global ADMIN_LAUNCH_RESULT
    ADMIN_LAUNCH_RESULT = "not_requested"
    if os.name != "nt":
        return True

    try:
        if ctypes.windll.shell32.IsUserAnAdmin() != 0:
            log.debug("[权限检查] 当前以管理员身份运行")
            return True
    except Exception:
        log.exception("[权限检查] 无法检查 Windows 管理员权限")
        return False

    # 使用 ShellExecuteW 请求 UAC，避免宿主进程直接 CreateProcess
    # requireAdministrator EXE 时遇到 ERROR_ELEVATION_REQUIRED。
    try:
        if getattr(sys, "frozen", False):
            executable = sys.executable
            parameters = subprocess.list2cmdline(sys.argv[1:])
        else:
            executable = sys.executable
            parameters = subprocess.list2cmdline([str(Path(__file__).resolve().with_name("launcher.py")), *sys.argv[1:]])

        shell32 = ctypes.WinDLL("shell32", use_last_error=True)
        shell_execute = shell32.ShellExecuteW
        shell_execute.restype = ctypes.c_void_p
        # SW_HIDE keeps the elevated background extension from opening a console window.
        ctypes.set_last_error(0)
        result = shell_execute(None, "runas", executable, parameters, str(ROOT), 0)
        if result and result > 32:
            ADMIN_LAUNCH_RESULT = "handoff"
            log.info("[权限检查] 已请求 Windows 以管理员权限重新启动 LOL Hex")
            return False

        error_code = int(result or 0)
        win_error = int(ctypes.get_last_error())
        if win_error == 1223 or error_code == 5:
            ADMIN_LAUNCH_RESULT = "cancelled"
            log.info("[权限检查] 用户取消了 LOL Hex 管理员权限请求")
            return False

        ADMIN_LAUNCH_RESULT = "failed"
        log.error("[权限检查] Windows 管理员启动失败，ShellExecuteW 返回：%s，LastError：%s", error_code, win_error)
        try:
            ctypes.windll.user32.MessageBoxW(
                None,
                "LOL Hex 必须以管理员身份运行，才能保证游戏内 F1 截图正常工作。\n"
                "管理员启动未成功，程序将退出。",
                "LOL Hex 管理员权限",
                0x10,
            )
        except Exception:
            pass
    except Exception as exc:
        ADMIN_LAUNCH_RESULT = "failed"
        log.exception("[权限检查] 请求管理员启动失败：%s", exc)
        try:
            ctypes.windll.user32.MessageBoxW(
                None,
                f"LOL Hex 必须以管理员身份运行。\n启动失败：{exc}",
                "LOL Hex 管理员权限",
                0x10,
            )
        except Exception:
            pass
    return False

def read_config():
    """读取主项目传入的 JSON 配置；独立启动时使用程序默认值。"""
    cfg = DEFAULT_CONFIG.copy()
    try:
        if CONFIG_PATH.is_file():
            payload = json.loads(CONFIG_PATH.read_text(encoding="utf-8-sig"))
            if isinstance(payload, dict):
                cfg.update({key: value for key, value in payload.items() if key in DEFAULT_CONFIG})
    except (OSError, json.JSONDecodeError) as exc:
        log.error("[配置] 读取 JSON 配置失败 %s：%s；使用默认值", CONFIG_PATH, exc)
    return cfg

_screenshot_log_lock = threading.Lock()
_screenshot_log_states = {}

# 截图目录在进程生命周期内固定；首次解析后复用，配置修改后重启生效。
_screenshot_dir_lock = threading.Lock()
_screenshot_dir_cache = None


def _log_screenshot_issue(key, message, exc):
    signature = f"{type(exc).__name__}: {exc}"
    with _screenshot_log_lock:
        if key in _screenshot_log_states:
            return
        _screenshot_log_states[key] = signature
    log.warning("%s：%s", message, exc)


def _clear_screenshot_issue(key, message):
    with _screenshot_log_lock:
        existed = _screenshot_log_states.pop(key, None) is not None
    if existed:
        log.info("%s", message)


def screenshot_dir(config=None):
    """返回本进程固定的截图目录；首次调用解析配置并确保目录存在。"""
    global _screenshot_dir_cache

    if _screenshot_dir_cache is not None:
        return _screenshot_dir_cache

    with _screenshot_dir_lock:
        if _screenshot_dir_cache is not None:
            return _screenshot_dir_cache

        config = config if config is not None else read_config()
        raw = str(config.get('screenshot_dir', 'screenshots/inbox') or 'screenshots/inbox')
        path = Path(os.path.expandvars(os.path.expanduser(raw)))
        if not path.is_absolute():
            path = ROOT / path

        try:
            path.mkdir(parents=True, exist_ok=True)
            _clear_screenshot_issue("configured_directory", "截图目录已恢复可用")
            _screenshot_dir_cache = path.resolve()
        except Exception as exc:
            _log_screenshot_issue(
                "configured_directory",
                f"截图目录不可用 {path}；回退到默认目录",
                exc,
            )
            fallback = SHOTS / 'inbox'
            fallback.mkdir(parents=True, exist_ok=True)
            _screenshot_dir_cache = fallback.resolve()

        return _screenshot_dir_cache

def read_json(path, default):
    try: return json.loads(path.read_text(encoding='utf-8'))
    except Exception: return default

def atomic_json(path, obj):
    tmp=path.with_suffix(path.suffix+'.tmp'); tmp.write_text(json.dumps(obj,ensure_ascii=False,indent=2),encoding='utf-8'); tmp.replace(path)

def normalize_assets(payload):
    """解析腾讯主数据；腾讯记录始终拥有相同 ID 的优先权。"""
    rows=payload.get('data') if isinstance(payload,dict) else payload
    if isinstance(payload,dict) and not isinstance(rows,list): rows=payload.get('list')
    if not isinstance(rows,list): raise ValueError('腾讯数据中没有 data/list 数组')
    out={}
    for r in rows:
        if not isinstance(r,dict): continue
        aid=str(r.get('augmentID') or r.get('id') or '').strip()
        name=str(r.get('name_cn') or r.get('name') or '').strip()
        if not aid or not name: continue
        icon=str(r.get('small_Icon') or r.get('icon') or '').strip()
        if icon.startswith('//'): icon='https:'+icon
        if icon and not icon.startswith(('http://','https://')): icon=''
        out[aid]={'id':aid,'name':name,'icon_url':icon,'level':str(r.get('level') or ''),'source':'tencent'}
    if not out: raise ValueError('腾讯数据中没有有效海克斯记录')
    return out


def cdragon_asset_url(asset_path):
    """将 CommunityDragon JSON 中的 LCU 资源路径转换为 raw CDN URL。"""
    path=str(asset_path or '').strip()
    prefix='/lol-game-data/assets/'
    if not path.startswith(prefix):
        return ''
    relative=path[len(prefix):].strip('/')
    if not relative or any(part in ('.','..') for part in relative.split('/')):
        return ''
    return (
        'https://raw.communitydragon.org/latest/plugins/rcp-be-lol-game-data/'
        'global/default/' + quote(relative.lower(), safe='/')
    )


def normalize_cdragon_assets(payload):
    """解析 CommunityDragon 大乱斗海克斯；保留历史条目，不按当前启用状态过滤。"""
    if not isinstance(payload,list):
        raise ValueError('CommunityDragon 数据不是数组')
    out={}
    for row in payload:
        if not isinstance(row,dict): continue
        aid=str(row.get('id') or '').strip()
        name=str(row.get('nameTRA') or '').strip()
        name_id=str(row.get('augmentNameId') or '').strip()
        icon_path=str(row.get('augmentSmallIconPath') or '')
        is_aram=name_id.startswith('ARAM_') or 'kiwi' in icon_path.lower()
        if not aid or not name or not is_aram: continue
        rarity=str(row.get('rarity') or '').strip()
        if rarity not in ('kSilver','kGold','kPrismatic'): rarity=''
        out[aid]={
            'id':aid,
            'name':name,
            'icon_url':cdragon_asset_url(icon_path),
            'level':rarity,
            'source':'cdragon',
        }
    if not out: raise ValueError('CommunityDragon 数据中没有有效的大乱斗海克斯记录')
    return out


def merge_cdragon_assets(tencent_assets,payload):
    """补齐腾讯缺失的 ID，并用 CommunityDragon 稀有度补全腾讯记录。"""
    supplements=normalize_cdragon_assets(payload)
    added=0
    rarity_updated=0
    valid_rarities=('kSilver','kGold','kPrismatic')
    for aid,item in supplements.items():
        if aid not in tencent_assets:
            tencent_assets[aid]=item
            added+=1
            continue

        # 腾讯主数据通常缺少稀有度字段。保留腾讯名称和图标，
        # 仅在稀有度缺失/无效时使用 CommunityDragon 的 rarity。
        current=tencent_assets[aid]
        if (
            isinstance(current,dict)
            and str(current.get('level') or '').strip() not in valid_rarities
            and item.get('level') in valid_rarities
        ):
            current['level']=item['level']
            rarity_updated+=1

    if rarity_updated:
        log.info('CommunityDragon 补全腾讯海克斯稀有度：%d 条',rarity_updated)
    return added

assets_lock=threading.RLock(); assets={}
state_lock=threading.RLock(); state={'cards':[],'updated_at':0}


def _update_assets_impl(force=False, cancel_event=None):
    global assets
    cancel_event = cancel_event or stop_event

    def cancelled():
        return cancel_event.is_set()

    try:
        if cancelled():
            return False
        r=requests.get(AUGMENTS_URL,timeout=20,headers={'User-Agent':'Mozilla/5.0'}); r.raise_for_status()
        if cancelled():
            return False
        new=normalize_assets(r.json())
        tencent_count=len(new)
        cdragon_added=0
        try:
            if cancelled():
                return False
            cr=requests.get(CDRAGON_AUGMENTS_URL,timeout=30,headers={'User-Agent':'Mozilla/5.0'})
            cr.raise_for_status()
            if cancelled():
                return False
            cdragon_added=merge_cdragon_assets(new,cr.json())
        except Exception as cdragon_error:
            if cancelled():
                return False
            # CommunityDragon 是补充源；其不可用不应阻止腾讯主数据正常更新。
            log.warning('CommunityDragon 海克斯补充失败，仅使用腾讯数据：%s',cdragon_error)
        log.info(
            '海克斯数据源合并：腾讯 %d 条，CommunityDragon 补充 %d 条，索引共 %d 条',
            tencent_count,cdragon_added,len(new)
        )
        digest=lambda x: hashlib.sha256(json.dumps(x,ensure_ascii=False,sort_keys=True).encode()).hexdigest()
        # assets 只会整体替换，不会原地修改；在锁内取得当前字典引用后，
        # 可在锁外完成序列化和摘要计算，避免阻塞截图匹配读取。
        with assets_lock:
            current_assets = assets
        changed = digest(new) != digest(current_assets)
        if cancelled():
            return False
        if changed:
            # 先在锁外持久化；写入失败时保留旧内存索引，避免内存与缓存不一致。
            atomic_json(ASSET_CACHE, new)
            with assets_lock:
                assets = new
            log.info('海克斯索引更新：%d 条', len(new))
        else:
            log.debug('海克斯索引无变化：%d 条', len(new))

        # 海克斯卡片会在截图识别时固化 level；索引补全稀有度后，
        # 同步修复已经保存的卡片，否则综合展示仍会继续使用旧的空等级。
        with state_lock:
            cards_changed=False
            for card in state.get('cards', []):
                if not isinstance(card,dict):
                    continue
                item=new.get(str(card.get('augment_id') or ''))
                rarity=str(item.get('level') or '').strip() if isinstance(item,dict) else ''
                if rarity in ('kSilver','kGold','kPrismatic') and card.get('level') != rarity:
                    card['level']=rarity
                    cards_changed=True
            if cards_changed:
                state['updated_at']=time.time()
                atomic_json(STATE_PATH,state)
                log.info('已为现有海克斯展示卡片补全品质颜色：%d 张',sum(
                    1 for card in state.get('cards',[])
                    if isinstance(card,dict) and card.get('level') in ('kSilver','kGold','kPrismatic')
                ))

        # 每次更新都从磁盘读取来源记录副本，避免依赖过期的进程内缓存。
        new_icon_sources=read_json(ICON_SOURCE_PATH,{})
        if not isinstance(new_icon_sources, dict):
            new_icon_sources = {}
        icon_sources_changed = False
        for aid,item in new.items():
            if cancelled():
                return False
            url=item.get('icon_url',''); dest=ICON_DIR/f'{aid}.png'
            if not url: continue
            # 本地文件存在且来源 URL 未变化时直接复用，避免每轮更新重复读取并校验全部 PNG。
            # 若图标损坏，可删除对应文件（或清空本地图标目录）后手动更新，缺失文件会自动重新下载。
            if dest.exists() and new_icon_sources.get(aid)==url:
                continue
            # 先写入同目录临时文件，完整解码并保存后再原子替换，避免中断留下损坏的正式 PNG。
            temp_dest = dest.with_name(f".{dest.name}.tmp")
            # 图片请求在独立资源线程中执行，10 秒超时；仅对临时网络错误有限重试。
            for attempt in range(3):
                if cancelled():
                    try:
                        temp_dest.unlink(missing_ok=True)
                    except OSError:
                        pass
                    return False
                try:
                    ir=requests.get(url,timeout=10,headers={'User-Agent':'Mozilla/5.0'})
                    ir.raise_for_status()
                    with Image.open(io.BytesIO(ir.content)) as im:
                        im.convert('RGBA').save(temp_dest,format='PNG')
                    os.replace(temp_dest, dest)
                    new_icon_sources[aid]=url
                    icon_sources_changed = True
                    break
                except (
                    requests.exceptions.Timeout,
                    requests.exceptions.ConnectionError,
                    requests.exceptions.ChunkedEncodingError,
                ) as e:
                    try:
                        temp_dest.unlink(missing_ok=True)
                    except OSError:
                        pass
                    if attempt < 2:
                        delay = attempt + 1
                        log.info(
                            '图标下载暂时失败 id=%s，%d/2 次重试，%d 秒后重试：%s',
                            aid, attempt + 1, delay, e
                        )
                        if cancel_event.wait(delay):
                            try:
                                temp_dest.unlink(missing_ok=True)
                            except OSError:
                                pass
                            return False
                        continue
                    log.warning('图标下载失败 id=%s，已重试 2 次：%s',aid,e)
                except Exception as e:
                    # HTTP 状态错误、图片格式错误等非临时网络问题不重试。
                    try:
                        temp_dest.unlink(missing_ok=True)
                    except OSError:
                        pass
                    log.warning('图标下载失败 id=%s：%s',aid,e)
                    break
        if cancelled():
            return False
        if icon_sources_changed:
            atomic_json(ICON_SOURCE_PATH,new_icon_sources)
        return True
    except Exception as e:
        log.warning('海克斯索引更新失败，保留本地缓存：%s',e); return False

_asset_update_mutex=threading.Lock()
def update_assets(force=False):
    # 自动检查与管理页手动检查串行执行，避免同时写入缓存或重复下载同一图标。
    if stop_event.is_set():
        return False
    with _asset_update_mutex:
        return _update_assets_impl(force, cancel_event=stop_event)

# LCU credentials and discovery are owned exclusively by the Go application service.
# Hex receives only a short-lived authenticated loopback IPC endpoint.
_lcu_lock = threading.RLock()
_LCU_BRIDGE_URL = os.environ.get("MY_LIVEHUB_LCU_URL", "").strip()
_LCU_BRIDGE_TOKEN = os.environ.get("MY_LIVEHUB_LCU_TOKEN", "").strip()
_lcu_credentials = None
_lcu_status = {
    "recognized": False, "available": False, "source": "",
    "message": "正在连接共享 LCU 服务", "checked_at": 0, "account": "",
}
_gameflow_phase = None
_lobby_member_count = None
_gameflow_last_error = None
_notify_bar_lobby_member_count_changed = lambda count: None


def _lcu_bridge_request(path, timeout=3, binary=False):
    if not _LCU_BRIDGE_URL or not _LCU_BRIDGE_TOKEN:
        raise RuntimeError("共享 LCU 服务尚未连接")
    response = requests.get(
        _LCU_BRIDGE_URL.rstrip('/') + '/request',
        params={'path': path},
        headers={'Authorization': 'Bearer ' + _LCU_BRIDGE_TOKEN,
                 'Accept': 'application/json,image/png'},
        timeout=timeout,
    )
    response.raise_for_status()
    return response.content if binary else response.json()


def lcu_request_json(path, timeout=3, credentials=None):
    if stop_event.is_set():
        raise RuntimeError("程序正在关闭，已取消新的 LCU 请求")
    if credentials is not None and get_lcu_credentials() != credentials:
        raise RuntimeError("LCU 会话已变化，已取消旧请求")
    return _lcu_bridge_request(path, timeout=timeout)


def lcu_request_bytes(path, timeout=3, credentials=None):
    if stop_event.is_set():
        raise RuntimeError("程序正在关闭，已取消新的 LCU 请求")
    if credentials is not None and get_lcu_credentials() != credentials:
        raise RuntimeError("LCU 会话已变化，已取消旧请求")
    return _lcu_bridge_request(path, timeout=timeout, binary=True)


def get_lcu_credentials():
    """返回共享桥接会话标识；绝不返回 LeagueClient 端口或原始凭据。"""
    with _lcu_lock:
        return _lcu_credentials


def client_status():
    with _lcu_lock:
        return dict(_lcu_status)


def lcu_is_available():
    with _lcu_lock:
        return bool(_lcu_status.get("recognized") and _lcu_status.get("available") and _lcu_credentials)


def _set_lobby_member_count(count):
    global _lobby_member_count
    with _lcu_lock:
        previous = _lobby_member_count
        if previous == count:
            return
        _lobby_member_count = count
    try:
        _notify_bar_lobby_member_count_changed(count)
    except Exception:
        log.exception("[组队人数] 通知战绩条更新失败")


def _refresh_lobby_member_count():
    with _lcu_lock:
        phase = _gameflow_phase
    if phase == "None":
        _set_lobby_member_count(None)
        return
    try:
        payload = lcu_request_json("/lol-lobby/v2/lobby")
        members = payload.get("members") if isinstance(payload, dict) else None
        if isinstance(members, list) and members:
            _set_lobby_member_count(len(members))
    except Exception as exc:
        log.debug("[组队人数] 读取共享 LCU 房间成员失败，保留上次有效人数：%s", exc)


def get_bar_lobby_member_count():
    with _lcu_lock:
        if _gameflow_phase == "None":
            return None
        return _lobby_member_count


def lcu_recognition_worker():
    """只读取应用级 LCU 管理器状态，不扫描进程、日志或 Lockfile。"""
    global _lcu_credentials, _gameflow_phase
    last_logged_status = None
    log.info("共享 LCU 状态订阅已启动")
    while not stop_event.is_set():
        previous_available = False
        with _lcu_lock:
            previous_available = bool(_lcu_status.get("available"))
        try:
            if not _LCU_BRIDGE_URL or not _LCU_BRIDGE_TOKEN:
                raise RuntimeError("共享 LCU IPC 配置缺失")
            response = requests.get(
                _LCU_BRIDGE_URL.rstrip('/') + '/status',
                headers={'Authorization': 'Bearer ' + _LCU_BRIDGE_TOKEN},
                timeout=3,
            )
            response.raise_for_status()
            payload = response.json()
            if not isinstance(payload, dict):
                raise RuntimeError("共享 LCU 状态响应格式无效")
            available = bool(payload.get("available"))
            with _lcu_lock:
                _lcu_credentials = (_LCU_BRIDGE_URL, _LCU_BRIDGE_TOKEN) if available else None
                _lcu_status.update({
                    "recognized": available,
                    "available": available,
                    "source": str(payload.get("source") or ""),
                    "message": str(payload.get("message") or ""),
                    "checked_at": time.time(),
                    "account": str(payload.get("account") or ""),
                })
                if not available:
                    _gameflow_phase = None
            if available:
                if not previous_available:
                    try:
                        notify_bar_lcu_recognized()
                    except Exception:
                        log.exception("[战绩条] 共享 LCU 首次识别成功后唤醒刷新线程失败")
                _refresh_lobby_member_count()
            else:
                _set_lobby_member_count(None)
            current = (available, str(payload.get("source") or ""), str(payload.get("account") or ""))
            if current != last_logged_status:
                log.info("共享 LCU 状态：available=%s，account=%s，source=%s", available, current[2] or "未知账号", current[1])
                last_logged_status = current
        except Exception as exc:
            with _lcu_lock:
                _lcu_credentials = None
                _lcu_status.update({
                    "recognized": False, "available": False, "source": "",
                    "message": str(exc), "checked_at": time.time(), "account": "",
                })
                _gameflow_phase = None
            _set_lobby_member_count(None)
            if last_logged_status != (False, "", ""):
                log.warning("共享 LCU 暂不可用：%s", exc)
                last_logged_status = (False, "", "")
        if stop_event.wait(5):
            break
    log.info("共享 LCU 状态订阅已停止")


def find_game_version():
    try:
        value = lcu_request_json("/lol-patch/v1/game-version")
        return str(value) if value is not None else ''
    except Exception as exc:
        log.debug('[LCU调试] 读取游戏版本失败：%s', exc)
        return ''


def get_gameflow_phase():
    global _gameflow_last_error
    credentials = get_lcu_credentials()
    if not credentials:
        return None, None
    try:
        phase = lcu_request_json("/lol-gameflow/v1/gameflow-phase", credentials=credentials)
        if isinstance(phase, str):
            phase = phase.strip()
            if phase:
                if _gameflow_last_error is not None:
                    log.info("共享 LCU 对局阶段接口已恢复")
                    _gameflow_last_error = None
                with _lcu_lock:
                    if _lcu_credentials != credentials:
                        return None, credentials
                return ('None' if phase.lower() == 'none' else phase), credentials
        error = f"无效阶段响应：{type(phase).__name__}"
        if error != _gameflow_last_error:
            log.warning("共享 LCU 对局阶段读取异常：%s", error)
        _gameflow_last_error = error
        return None, credentials
    except Exception as exc:
        error = f"{type(exc).__name__}: {exc}"
        if error != _gameflow_last_error:
            log.warning("共享 LCU 对局阶段读取失败：%s", error)
        _gameflow_last_error = error
        return None, credentials


cleanup_lock = threading.Lock()
processed_files_lock = threading.Lock()
cleanup_generation = 0

def _clear_directory_contents(folder):
    """删除目录内全部内容，保留目录本身；子目录整体递归删除。"""
    folder = Path(folder)
    folder.mkdir(parents=True, exist_ok=True)
    deleted = 0
    failures = 0

    for candidate in folder.iterdir():
        try:
            # 符号链接按链接本身删除，绝不跟随链接清理目标目录。
            if candidate.is_symlink():
                candidate.unlink()
            elif candidate.is_dir():
                shutil.rmtree(candidate)
            else:
                candidate.unlink()
            deleted += 1
        except OSError as exc:
            failures += 1
            log.warning('清理目录内容失败 %s：%s', candidate, exc)

    return deleted, failures


def cleanup_match_data(reason):
    """清空卡片与截图目录内容，保留目录本身；返回是否所有清理操作均成功。"""
    global cleanup_generation
    with cleanup_lock:
        with state_lock:
            # 先持久化候选状态；写入失败时保留原内存状态和截图文件。
            new_state = dict(state)
            new_state['cards'] = []
            new_state['updated_at'] = time.time()
            atomic_json(STATE_PATH, new_state)
            state.clear()
            state.update(new_state)
            cleanup_generation += 1

        deleted = 0
        failures = 0
        folder = screenshot_dir()
        try:
            folder_deleted, folder_failures = _clear_directory_contents(folder)
            deleted += folder_deleted
            failures += folder_failures
        except OSError as exc:
            failures += 1
            log.warning('清空截图目录失败 %s：%s', folder, exc)

        with processed_files_lock:
            processed_files.clear()
        log.info(
            '[对局清理] %s；已清理目录项 %d 项，失败 %d 项',
            reason,
            deleted,
            failures
        )
        return failures == 0


def cleanup_legacy_processed_directory():
    """移除旧版本创建的截图备份目录；不触碰当前配置的截图目录。"""
    legacy = SHOTS / 'processed'
    try:
        configured = screenshot_dir().resolve()
        legacy_resolved = legacy.resolve()

        # 用户可能将截图目录配置在旧目录内部；这种情况下不能删除它。
        if configured == legacy_resolved or configured.is_relative_to(legacy_resolved):
            return

        if legacy.is_symlink():
            legacy.unlink()
        elif legacy.is_dir():
            shutil.rmtree(legacy)
        elif legacy.exists():
            legacy.unlink()
        else:
            return

        log.info('[启动清理] 已移除旧版截图备份目录')
    except OSError as exc:
        log.warning('[启动清理] 移除旧版截图备份目录失败：%s', exc)


def gameflow_worker():
    """状态1每10秒检查并清理一次，清理成功后本轮不再重复；状态2每30秒仅检查阶段。"""
    global _gameflow_phase

    state1_phases = {'Matchmaking', 'ReadyCheck', 'ChampSelect'}
    gaming_phases = {
        'GameStart',
        'InProgress',
        'WaitingForStats',
        'PreEndOfGame',
        'EndOfGame',
        'Reconnect',
    }
    last_phase = None
    last_monitor_state = None
    was_gaming = False
    cleanup_completed = False
    last_identity = None

    while not stop_event.is_set():
        try:
            phase, phase_credentials = get_gameflow_phase()

            if phase_credentials is None:
                # LCU 已断开；清除线程本地状态，避免重连后继承上一会话。
                last_identity = None
                last_phase = None
                last_monitor_state = None
                was_gaming = False
                cleanup_completed = False
            elif phase is None:
                # 请求失败或请求期间凭据切换；保留状态等待下一次有效响应。
                pass
            else:
                with _lcu_lock:
                    # 再次在提交阶段状态的临界区核对凭据，封住请求返回后的切换窗口。
                    if _lcu_credentials != phase_credentials:
                        phase = None
                    else:
                        identity = (
                            phase_credentials,
                            _lcu_status.get("account", ""),
                        )
                        if identity != last_identity:
                            # 新凭据或新账号会话不能继承上一会话的阶段与清理标记。
                            last_phase = None
                            last_monitor_state = None
                            was_gaming = False
                            cleanup_completed = False
                            last_identity = identity
                        _gameflow_phase = phase

            if phase is not None:
                if phase != last_phase:
                    log.info(
                        '[对局阶段] %s -> %s',
                        last_phase or '未知/未连接',
                        phase
                    )

                is_gaming = phase in gaming_phases
                if was_gaming and not is_gaming:
                    log.info(
                        '[对局阶段] 检测到离开对局：%s -> %s；通知战绩条立即刷新',
                        last_phase or '未知阶段',
                        phase
                    )
                    try:
                        notify_bar_game_ended()
                    except Exception:
                        log.exception('[战绩条] 发送对局结束通知失败')

                was_gaming = is_gaming
                monitor_state = '状态1' if phase in state1_phases else '状态2'

                if monitor_state != last_monitor_state:
                    # 每次重新进入状态1，都开启新一轮清理；
                    # 离开状态1进入状态2时，也重置标记。
                    cleanup_completed = False

                # 先记录本次有效阶段。即使清理过程抛出异常，
                # 也能保留状态1并在10秒后重试，而不是退回30秒。
                last_phase = phase
                last_monitor_state = monitor_state

                if monitor_state == '状态1' and not cleanup_completed:
                    completed = cleanup_match_data(
                        '检测到进入状态1，清理上一局或启动前残留'
                    )
                    if completed:
                        cleanup_completed = True
                    else:
                        log.warning(
                            '[选英雄清理] 本次清理未完全成功；将在下一次状态1检测时重试'
                        )

        except Exception:
            log.exception('[对局阶段] 检测过程中发生异常')

        # LCU 读取失败时沿用上一次成功识别的监控状态；
        # 程序启动后尚无有效状态时，按状态2的30秒周期重试。
        interval = 10 if last_monitor_state == '状态1' else 30
        stop_event.wait(interval)


def asset_worker():
    # 配置没有运行时编辑入口，启动时读取一次；修改 JSON 后重启生效。
    cfg = read_config()
    interval = max(60, int(cfg.get('asset_check_interval', '3600') or 3600))
    version_interval = max(10, int(cfg.get('version_check_interval', '3600') or 3600))
    last = 0
    next_version_check = 0
    version = ''
    retry_delay = 60

    while not stop_event.is_set():
        now = time.time()

        if now >= next_version_check:
            current = find_game_version()
            # 读取成功后按配置间隔检查；LCU 未启动或暂时不可用时，
            # 60 秒后重试，避免启动阶段失败后等待完整的版本检查周期。
            next_version_check = now + (version_interval if current else 60)

            if current and version and current != version:
                log.info(
                    '检测到游戏版本变化：%s -> %s，立即刷新索引',
                    version, current
                )
                if update_assets(True):
                    last = now
                    retry_delay = 60
                else:
                    # 版本变化触发的更新失败也进入统一退避调度；
                    # 将下一次资源检查安排在 retry_delay 后，避免等待完整小时。
                    last = now + retry_delay - interval
                    retry_delay = min(retry_delay * 5, 1800)

            if current:
                version = current

        if now - last >= interval:
            if update_assets():
                last = now
                retry_delay = 60
            else:
                # 失败后按递增退避时间重试，不再额外等待完整资源检查周期。
                if stop_event.wait(retry_delay):
                    break
                retry_delay = min(retry_delay * 5, 1800)
                last = time.time() - interval

        # 配置仅在启动时读取；直接等待下一项任务到期，不做配置轮询。
        next_asset_check = last + interval
        wait_seconds = max(
            0,
            min(next_version_check, next_asset_check) - time.time()
        )
        if stop_event.wait(wait_seconds):
            break

# Hex is a client of the application-scoped OCR worker. It never creates a
# RapidOCR engine; the shared worker process owns the single engine instance.
def ocr_text(image_path):
    base_url = os.environ.get("MY_LIVEHUB_OCR_URL", "").strip()
    token = os.environ.get("MY_LIVEHUB_OCR_TOKEN", "").strip()
    if not base_url or not token:
        return '', '共享 OCR 服务尚未连接'
    try:
        response = requests.post(
            base_url.rstrip('/') + '/recognize',
            json={'image_path': str(image_path)},
            headers={'Authorization': 'Bearer ' + token},
            timeout=30,
        )
        if response.status_code != 200:
            return '', f'共享 OCR 服务返回 HTTP {response.status_code}'
        payload = response.json()
        if not isinstance(payload, dict):
            return '', '共享 OCR 服务响应格式无效'
        return str(payload.get('text') or ''), str(payload.get('error') or '')
    except Exception as exc:
        return '', f'共享 OCR 请求失败：{type(exc).__name__}: {exc}'


def run_ocr_worker():
    """独立共享 OCR worker；RapidOCR 仅在此进程中初始化一次。"""
    host = os.environ.get('MY_LIVEHUB_OCR_WORKER_HOST', '127.0.0.1')
    port = int(os.environ.get('MY_LIVEHUB_OCR_WORKER_PORT', '0'))
    token = os.environ.get('MY_LIVEHUB_OCR_WORKER_TOKEN', '')
    if host != '127.0.0.1' or not 1 <= port <= 65535 or not token:
        raise RuntimeError('共享 OCR worker 启动参数无效')

    from rapidocr_onnxruntime import RapidOCR
    cfg = read_config()
    cpu_count = os.cpu_count() or 1
    try:
        intra_threads = min(cpu_count, max(1, int(cfg.get('ocr_intra_op_num_threads', 2))))
    except (TypeError, ValueError):
        intra_threads = min(2, cpu_count)
    try:
        inter_threads = min(cpu_count, max(1, int(cfg.get('ocr_inter_op_num_threads', 1))))
    except (TypeError, ValueError):
        inter_threads = 1

    engine = RapidOCR(
        intra_op_num_threads=intra_threads,
        inter_op_num_threads=inter_threads,
    )
    worker_app = Flask('my_livehub_shared_ocr')
    server_holder = {'server': None}

    def authorized():
        return request.headers.get('Authorization', '') == 'Bearer ' + token

    @worker_app.get('/health')
    def worker_health():
        if not authorized():
            return jsonify({'error': 'unauthorized'}), 401
        return jsonify({'status': 'ready'})

    @worker_app.post('/recognize')
    def worker_recognize():
        if not authorized():
            return jsonify({'error': 'unauthorized'}), 401
        payload = request.get_json(silent=True)
        image_path = Path(str(payload.get('image_path') or '')).expanduser() if isinstance(payload, dict) else None
        if image_path is None or not image_path.is_absolute() or not image_path.is_file():
            return jsonify({'text': '', 'error': '图片文件不存在或路径无效'}), 400
        try:
            result, _ = engine(str(image_path))
            if not result:
                return jsonify({'text': '', 'error': '未识别到文字'})
            texts = []
            for row in result:
                try:
                    value = str(row[1]).strip()
                    if value:
                        texts.append(value)
                except Exception:
                    pass
            return jsonify({'text': ''.join(texts), 'error': ''})
        except Exception as exc:
            log.exception('[OCR worker] 识别失败')
            return jsonify({'text': '', 'error': f'{type(exc).__name__}: {exc}'}), 500

    @worker_app.post('/shutdown')
    def worker_shutdown():
        if not authorized():
            return jsonify({'error': 'unauthorized'}), 401
        server = server_holder.get('server')
        if server is not None:
            threading.Thread(target=server.shutdown, daemon=True).start()
        return jsonify({'status': 'stopping'})

    from werkzeug.serving import make_server
    server = make_server(host, port, worker_app, threaded=True)
    server_holder['server'] = server
    log.info('[OCR worker] 共享 RapidOCR 引擎已初始化，监听 127.0.0.1:%s', port)
    server.serve_forever()
    server.server_close()
    return 0

def norm_name(s): return re.sub(r'[\s\W_]+','',str(s or '').lower(),flags=re.UNICODE)

def match_asset(text, is_mutated=False):
    if not text:
        return None, 'OCR 未识别到名称'

    text = str(text).strip()

    # 兼容 OCR 偶尔识别出质变前缀的情况
    text = re.sub(
        r'^已质变\s*[:：]\s*',
        '',
        text
    ).strip()

    if not text:
        return None, 'OCR 预处理后名称为空'

    # 资源索引只整体替换、不原地修改；保留当前字典引用即可，
    # 无需每次匹配都复制完整 values 列表。
    with assets_lock:
        items = assets

    # 优先按原始名称精确匹配，保留标点差异。
    exact_raw = [
        a for a in items.values()
        if str(a['name']).strip() == text
    ]

    if exact_raw:
        # 完全匹配即使对应多个 ID，也按资源索引顺序使用第一个结果。
        asset = dict(exact_raw[0])
        asset['display_name'] = (
            f"已质变：{asset['name']}"
            if is_mutated
            else asset['name']
        )
        return asset, ''

    # 每个资源名称只规范化一次，供完全匹配和后续包含匹配共同复用。
    norm = norm_name(text)
    normalized_items = [
        (a, norm_name(a['name']))
        for a in items.values()
    ]

    # 规范化后的完全匹配
    exact = [
        a for a, normalized_name in normalized_items
        if normalized_name == norm
    ]

    if exact:
        # 规范化后的完全匹配同样优先取第一个结果。
        asset = dict(exact[0])
        asset['display_name'] = (
            f"已质变：{asset['name']}"
            if is_mutated
            else asset['name']
        )
        return asset, ''

    # 安全的包含匹配；复用上面已计算的规范化名称。
    candidates = [
        a for a, normalized_name in normalized_items
        if len(normalized_name) >= 3
        and (
            normalized_name in norm
            or norm in normalized_name
        )
    ]

    uniq = {
        a['id']: a
        for a in candidates
    }

    if len(uniq) == 1:
        asset = dict(next(iter(uniq.values())))
        asset['display_name'] = (
            f"已质变：{asset['name']}"
            if is_mutated
            else asset['name']
        )
        return asset, ''

    if len(uniq) > 1:
        return None, '名称匹配存在歧义，未自动猜测'

    return None, 'OCR 文本未匹配到海克斯名称'

def _process_screenshot_locked(path):
    """在 cleanup_lock 保护下处理截图；True 表示已完成，False 表示应重试。"""
    # 若清理发生在 OCR 期间，丢弃旧任务结果，避免上一局卡片重新出现。
    with state_lock: generation_at_start = cleanup_generation
    # Wait until file size stabilizes to avoid reading a partial PNG.
    old=-1; stable=0
    for _ in range(10):
        try: size=path.stat().st_size
        except OSError:
            log.debug('截图文件暂时无法读取，稍后重试：%s', path.name)
            return False
        if size>0 and size==old: stable+=1
        else: stable=0
        if stable>=2: break
        old=size; time.sleep(.5)

    if stable < 2:
        log.debug('截图文件在等待期限内未稳定，稍后重试：%s', path.name)
        return False

    # 程序重启后，遗留截图可能再次被扫描；已有卡片则无需重复执行 OCR。
    with state_lock:
        if any(
            str(existing.get('filename', '')) == path.name
            for existing in state['cards']
        ):
            log.debug('截图已存在于卡片列表，跳过重复识别：%s', path.name)
            return True

    text, err = ocr_text(path)
    item, match_err = match_asset(text)

    card={'key':f'{path.name}-{time.time_ns()}','filename':path.name,'ocr_text':text,'name':item['name'] if item else '', 'augment_id':item['id'] if item else '', 'reason':err or match_err, 'level': item.get('level', '') if item else '', 'created_at':datetime.now().strftime('%Y-%m-%d %H:%M:%S')}

    with state_lock:
        if generation_at_start != cleanup_generation or not path.exists():
            log.debug('截图处理结果已因对局清理或文件变动而丢弃，保留重试机会：%s', path.name)
            return False

        # 先构造候选状态并持久化；只有写入成功后才更新内存，
        # 避免磁盘写入失败时内存已包含卡片，导致 watcher 重试被重复检查短路。
        new_state = dict(state)
        new_cards = list(state['cards'])
        new_cards.append(card)
        new_state['cards'] = new_cards[-100:]
        new_state['updated_at'] = time.time()
        atomic_json(STATE_PATH, new_state)
        state.clear()
        state.update(new_state)

    log_method = log.error if err.startswith('OCR 初始化或识别失败：') else log.info
    log_method(
        '截图识别：%s | OCR=%s | 匹配=%s | 原因=%s',
        path.name,
        text,
        card['name'] or '未匹配',
        card['reason'],
    )
    return True


def process_screenshot(path):
    """串行化截图识别、处理标记与对局清理，避免清理后写回旧标记。"""
    with cleanup_lock:
        processed = _process_screenshot_locked(path)
        if processed:
            _mark_processed_file(path.name)
        return processed

stop_event=threading.Event(); processed_files=OrderedDict(); PROCESSED_FILES_LIMIT=100; update_status_lock=threading.Lock(); update_status={'running':False,'message':'尚未手动检查','updated_at':0}; manual_update_lock=threading.Lock()
manual_update_threads = set()
def _mark_processed_file(name):
    with processed_files_lock:
        processed_files[name] = None
        processed_files.move_to_end(name)
        while len(processed_files) > PROCESSED_FILES_LIMIT:
            processed_files.popitem(last=False)


def _is_processed_file(name):
    with processed_files_lock:
        return name in processed_files


def _forget_processed_file(name):
    with processed_files_lock:
        processed_files.pop(name, None)


def screenshot_watcher():
    """目录变化或存在未完成截图时枚举文件；配置在启动时读取，修改后重启生效。"""
    cfg = read_config()
    folder = screenshot_dir(cfg)
    try:
        scan_interval = max(
            0.2,
            float(cfg.get('scan_interval', '1') or 1)
        )
    except (TypeError, ValueError) as exc:
        log.warning('[截图监控] 配置的扫描间隔无效，使用默认值1秒：%s', exc)
        scan_interval = 1.0
    directory_signature = None

    def scan_pending_screenshots():
        """按原有顺序处理未完成截图；返回是否仍有文件需要重试。"""
        files = [
            path for path in folder.glob('GameShot_*.png')
            if not _is_processed_file(path.name)
        ]
        files.sort(key=lambda path: path.stat().st_mtime)
        retry_pending = False
        for path in files:
            if not process_screenshot(path):
                retry_pending = True
        _clear_screenshot_issue("watcher_scan", "截图目录扫描已恢复")
        return retry_pending

    while not stop_event.is_set():
        try:
            stat_result = folder.stat()
            _clear_screenshot_issue("watcher_stat", "截图目录状态读取已恢复")
            current_signature = (
                stat_result.st_mtime_ns,
                stat_result.st_ctime_ns,
            )

            if current_signature != directory_signature:
                # 在枚举前记录指纹。若枚举期间又有新截图写入，
                # 目录时间会再次变化，下一轮仍会触发扫描。
                directory_signature = current_signature
                # 保留现有扫描频率；下一轮重新枚举未完成文件，避免目录指纹不变时漏掉重试。
                if scan_pending_screenshots():
                    directory_signature = None
        except OSError as exc:
            # 无法读取目录元数据时退回原有扫描方式，避免漏掉截图。
            directory_signature = None
            _log_screenshot_issue(
                "watcher_stat",
                "[截图监控] 读取目录状态失败，执行完整扫描",
                exc,
            )
            try:
                if scan_pending_screenshots():
                    directory_signature = None
            except Exception as scan_exc:
                _log_screenshot_issue("watcher_scan", "扫描截图目录异常", scan_exc)
        except Exception as exc:
            directory_signature = None
            _log_screenshot_issue("watcher_scan", "扫描截图目录异常", exc)

        stop_event.wait(scan_interval)

BASE_DIR = (
    os.path.dirname(sys.executable)
    if getattr(sys, 'frozen', False)
    else os.path.dirname(os.path.abspath(__file__))
)

app = Flask(
    __name__,
    template_folder=os.path.join(BASE_DIR, 'templates'),
    static_folder=os.path.join(BASE_DIR, 'static')
)

# 由 Hex 自身记录 PID，并持有 Werkzeug 服务对象以便执行有序关闭。
PID_FILE = Path(BASE_DIR) / 'lol_hex_display.pid'
HTTP_SERVER = None
INSTANCE_MUTEX_HANDLE = None
_shutdown_lock = threading.Lock()
_shutdown_started = False


def release_single_instance_mutex():
    """关闭本进程持有的单实例互斥锁句柄；进程异常退出时由 Windows 自动回收。"""
    global INSTANCE_MUTEX_HANDLE
    handle = INSTANCE_MUTEX_HANDLE
    INSTANCE_MUTEX_HANDLE = None
    if handle:
        try:
            kernel32 = ctypes.WinDLL("kernel32", use_last_error=True)
            kernel32.CloseHandle.argtypes = [ctypes.c_void_p]
            kernel32.CloseHandle.restype = ctypes.c_bool
            if not kernel32.CloseHandle(handle):
                log.warning("关闭 LOL Hex 单实例互斥锁句柄失败，错误码：%s", ctypes.get_last_error())
        except Exception:
            log.exception("关闭 LOL Hex 单实例互斥锁句柄时发生异常")


EXIT_ALREADY_RUNNING = 17


def acquire_single_instance_mutex():
    """同一安装目录、同一 Windows 会话只允许一个 LOL Hex 进程进入运行阶段。"""
    global INSTANCE_MUTEX_HANDLE
    if os.name != "nt":
        return True
    if INSTANCE_MUTEX_HANDLE:
        return True

    # 按安装目录区分互斥锁，避免不同目录下的独立安装互相阻止启动。
    install_id = hashlib.sha256(str(Path(ROOT).resolve()).casefold().encode("utf-8")).hexdigest()[:16]
    mutex_name = f"Local\\BiliLiveDanmaku.LOLHexDisplay.{install_id}"
    kernel32 = ctypes.WinDLL("kernel32", use_last_error=True)
    kernel32.CreateMutexW.argtypes = [ctypes.c_void_p, ctypes.c_bool, ctypes.c_wchar_p]
    kernel32.CreateMutexW.restype = ctypes.c_void_p
    kernel32.CloseHandle.argtypes = [ctypes.c_void_p]
    kernel32.CloseHandle.restype = ctypes.c_bool

    # 避免把之前 API 遗留的 LastError 误认为互斥锁已存在。
    kernel32.SetLastError(0)
    handle = kernel32.CreateMutexW(None, False, mutex_name)
    if not handle:
        error_code = ctypes.get_last_error()
        raise ctypes.WinError(error_code)

    if ctypes.get_last_error() == 183:  # ERROR_ALREADY_EXISTS
        kernel32.CloseHandle(handle)
        log.warning("检测到同一安装目录的 LOL Hex 已在运行，本次重复启动将直接退出。")
        return False

    INSTANCE_MUTEX_HANDLE = int(handle)
    atexit.register(release_single_instance_mutex)
    log.debug("已取得 LOL Hex 单实例互斥锁。")
    return True


def _current_process_creation_time():
    """读取 Windows 内核记录的进程创建时间，用于识别 PID 是否被复用。"""
    if os.name != 'nt':
        return None

    class FILETIME(ctypes.Structure):
        _fields_ = [('dwLowDateTime', ctypes.c_ulong), ('dwHighDateTime', ctypes.c_ulong)]

    try:
        kernel32 = ctypes.windll.kernel32
        kernel32.GetCurrentProcess.restype = ctypes.c_void_p
        kernel32.GetProcessTimes.argtypes = [
            ctypes.c_void_p, ctypes.POINTER(FILETIME), ctypes.POINTER(FILETIME),
            ctypes.POINTER(FILETIME), ctypes.POINTER(FILETIME),
        ]
        kernel32.GetProcessTimes.restype = ctypes.c_bool
        creation = FILETIME()
        exit_time = FILETIME()
        kernel_time = FILETIME()
        user_time = FILETIME()
        if not kernel32.GetProcessTimes(
            kernel32.GetCurrentProcess(), ctypes.byref(creation), ctypes.byref(exit_time),
            ctypes.byref(kernel_time), ctypes.byref(user_time),
        ):
            raise ctypes.WinError(ctypes.get_last_error())
        return (int(creation.dwHighDateTime) << 32) | int(creation.dwLowDateTime)
    except Exception:
        log.exception('读取 Hex 进程创建时间失败，PID 文件将无法用于跨进程身份核验')
        return None


def write_pid_file():
    """记录 PID 和内核进程创建时间，防止 PID 复用导致误认其他进程。"""
    record = {
        'pid': os.getpid(),
        'creation_time': _current_process_creation_time(),
    }
    # My-LiveHub supplies a one-run token to distinguish its elevated worker
    # from an independently started or pre-existing LOL Hex instance.
    if MANAGER_TOKEN:
        record['manager_token'] = MANAGER_TOKEN
    temp_path = PID_FILE.with_suffix('.pid.tmp')
    temp_path.write_text(json.dumps(record, separators=(',', ':')), encoding='utf-8')
    os.replace(temp_path, PID_FILE)
    log.debug('Hex 进程 PID 和身份信息已记录：%s', os.getpid())


def remove_pid_file():
    """只删除 PID 和进程创建时间均属于当前进程的记录，避免误删新实例记录。"""
    try:
        if not PID_FILE.is_file():
            return
        payload = json.loads(PID_FILE.read_text(encoding='utf-8'))
        if not isinstance(payload, dict) or payload.get('pid') != os.getpid():
            return
        current_creation_time = _current_process_creation_time()
        if os.name == 'nt':
            if current_creation_time is None or payload.get('creation_time') != current_creation_time:
                return
        elif payload.get('creation_time') is not None:
            return
        PID_FILE.unlink()
        log.debug('Hex PID 文件已清理')
    except (OSError, ValueError, TypeError):
        log.exception('清理 Hex PID 文件失败')


def request_server_shutdown():
    """在独立线程调用 server.shutdown，避免 HTTP 请求线程自身死锁。"""
    global _shutdown_started
    with _shutdown_lock:
        if _shutdown_started:
            return
        server = HTTP_SERVER
        if server is None:
            return
        _shutdown_started = True
        try:
            threading.Thread(
                target=server.shutdown,
                daemon=True,
                name='HexHttpShutdown'
            ).start()
        except Exception:
            _shutdown_started = False
            log.exception('启动 Hex HTTP 关闭线程失败')

atexit.register(remove_pid_file)
(
    notify_bar_game_ended,
    start_bar_worker,
    stop_bar_worker,
    _notify_bar_lobby_member_count_changed,
    notify_bar_lcu_recognized,
) = register_bar_routes(
    app, get_lcu_credentials, BASE_DIR,
    client_is_recognized=lambda: client_status()["recognized"],
    lcu_is_available=lcu_is_available,
    get_lobby_member_count=get_bar_lobby_member_count,
    lcu_request=lcu_request_json,
    lcu_request_bytes=lcu_request_bytes,
)
# 关闭 Flask/Werkzeug 的 HTTP 请求访问日志
logging.getLogger('werkzeug').setLevel(logging.WARNING)

@app.get('/')
def manager(): return render_template('manager.html')
@app.get('/display')
def display(): return render_template('display.html')
@app.get('/api/health')
def api_health():
    """跨域健康检查，供 My-LiveHub 综合展示判断 Hex 图层是否可用。"""
    response = jsonify({
        'ready': HTTP_SERVER is not None,
        'running': HTTP_SERVER is not None,
    })
    response.headers['Access-Control-Allow-Origin'] = '*'
    response.headers['Cache-Control'] = 'no-store'
    return response


@app.get('/api/client-status')
def api_client_status():
    return jsonify(client_status())


@app.get('/api/runtime-status')
def api_runtime_status():
    try:
        is_admin = bool(ctypes.windll.shell32.IsUserAnAdmin()) if os.name == 'nt' else True
    except Exception:
        is_admin = False
    return jsonify({
        'is_admin': is_admin,
        'f1_registered': F1_HOTKEY_REGISTERED,
        'f1_error': F1_HOTKEY_ERROR,
    })


@app.get('/api/state')
def api_state():
    with state_lock:
        cards = [dict(card) for card in state['cards']]
        updated_at = state.get('updated_at', 0)

    with assets_lock:
        count = len(assets)

    return jsonify({
        'cards': cards,
        'updated_at': updated_at,
        'asset_count': count,
        'screenshot_dir': str(screenshot_dir())
    })
@app.post('/api/action')
def api_action():
    data = request.get_json(silent=True) or {}
    if data.get('action') == 'delete':
        # 单张卡片删除与 watcher 截图识别串行化，避免删除后识别结果重新写回。
        with cleanup_lock:
            return _api_action_impl(data)
    return _api_action_impl(data)


def _api_action_impl(data):
    action=data.get('action'); key=str(data.get('key',''))
    removed=[]
    with state_lock:
        if action == 'shutdown':
            log.info('收到主程序关闭请求，Hex 管理员进程开始执行有序退出')
            request_server_shutdown()
            return jsonify({'ok': True, 'message': 'Hex 正在退出'})
        if action in ('delete', 'up', 'down'):
            # 先在副本中修改并持久化，成功后再提交到内存状态。
            new_state = dict(state)
            new_cards = list(state['cards'])
            if action=='delete':
                target=next((c for c in new_cards if str(c.get('key'))==key),None)
                if target is None: return jsonify({'ok':False,'error':'找不到要删除的卡片记录'}),404
                new_cards=[c for c in new_cards if str(c.get('key'))!=key]
                filename=Path(str(target.get('filename',''))).name
                if filename and filename==str(target.get('filename','')):
                    removed.append(screenshot_dir()/filename)
            else:
                idx=next((i for i,c in enumerate(new_cards) if str(c.get('key'))==key),-1)
                j=idx+(-1 if action=='up' else 1)
                if idx>=0 and 0<=j<len(new_cards):
                    new_cards[idx],new_cards[j]=new_cards[j],new_cards[idx]

            new_state['cards'] = new_cards
            new_state['updated_at'] = time.time()
            atomic_json(STATE_PATH, new_state)
            state.clear()
            state.update(new_state)
        elif action != 'clear':
            return jsonify({'ok':False,'error':'未知操作'}),400
    deleted=[]; failures=[]
    if action=='clear':
        cleanup_match_data('用户在管理页手动清空')
    else:
        for candidate in removed:
            forget_processed = False
            try:
                # Only unlink a direct child of the configured screenshot directory.
                if candidate.parent.resolve()==screenshot_dir().resolve():
                    if candidate.is_file():
                        candidate.unlink()
                        deleted.append(str(candidate))
                        forget_processed = True
                    elif not candidate.exists():
                        # 文件已不存在，后续目录扫描也不可能再次处理它。
                        forget_processed = True
            except OSError as e:
                failures.append(f'{candidate}: {e}')
            if forget_processed:
                _forget_processed_file(candidate.name)
    return jsonify({'ok':True,'deleted_count':len(deleted),'delete_failures':failures})

@app.post('/api/update-assets')
def api_update_assets():
    # 与停止流程共享门闩：停止开始后不再允许创建新的手动更新线程。
    with manual_update_lock:
        if stop_event.is_set():
            return jsonify({'ok':False,'running':False,'message':'LOL Hex 正在停止，不能启动新的更新任务'}),503
        # 如果自动检查或其他手动检查正在运行，不再排队启动重复任务。
        if not _asset_update_mutex.acquire(blocking=False):
            return jsonify({'ok':True,'running':True,'message':'自动或手动更新任务正在执行，请稍候'}),202
        with update_status_lock:
            if update_status['running']:
                _asset_update_mutex.release()
                return jsonify({'ok':True,'running':True,'message':'更新任务已在执行，请稍候'}),202
            update_status.update({'running':True,'message':'正在请求腾讯与 CommunityDragon 海克斯数据源…','updated_at':time.time()})

        def worker():
            ok = False
            try:
                ok = _update_assets_impl(False, cancel_event=stop_event)
                if stop_event.is_set():
                    message = 'LOL Hex 正在停止，手动更新任务已取消。'
                else:
                    message = '检查完成；请查看日志了解数据是否变化及图标下载情况。' if ok else '请求或数据校验失败，已保留上一份有效缓存。'
            except Exception as e:
                log.exception('手动更新海克斯数据失败')
                message = f'更新失败：{type(e).__name__}: {e}'
            finally:
                _asset_update_mutex.release()
                with update_status_lock:
                    update_status.update({'running':False,'message':message,'updated_at':time.time(),'ok':ok})
                with manual_update_lock:
                    manual_update_threads.discard(threading.current_thread())

        worker_thread = threading.Thread(target=worker, daemon=True, name='ManualAssetUpdater')
        manual_update_threads.add(worker_thread)
        try:
            worker_thread.start()
        except Exception as exc:
            manual_update_threads.discard(worker_thread)
            _asset_update_mutex.release()
            message = f'无法启动海克斯数据更新线程：{type(exc).__name__}: {exc}'
            log.exception('启动手动海克斯数据更新线程失败')
            with update_status_lock:
                update_status.update({'running': False, 'message': message, 'updated_at': time.time(), 'ok': False})
            return jsonify({'ok': False, 'running': False, 'message': message}), 500
    return jsonify({'ok':True,'running':True,'message':'已开始检查海克斯数据接口'})

@app.post('/api/reset-update-assets')
def api_reset_update_assets():
    # 停止流程开始后不再创建新的索引重建任务。
    if stop_event.is_set():
        return jsonify({
            'ok': False,
            'running': False,
            'message': 'LOL Hex 正在停止，不能启动新的索引重建任务'
        }), 503

    # 与自动更新、普通手动更新共用同一把锁，避免清空与更新并发。
    if not _asset_update_mutex.acquire(blocking=False):
        return jsonify({
            'ok': False,
            'running': True,
            'message': '当前已有海克斯数据更新任务，请结束后再清空'
        }), 409

    with update_status_lock:
        if update_status['running']:
            _asset_update_mutex.release()
            return jsonify({
                'ok': False,
                'running': True,
                'message': '海克斯数据更新任务正在执行，请稍候'
            }), 409
        update_status.update({
            'running': True,
            'message': '正在清空本地海克斯索引…',
            'updated_at': time.time(),
            'ok': None
        })

    def worker():
        global assets
        try:
            # 先删除持久化索引；删除失败时不改变内存索引，避免状态不一致。
            if ASSET_CACHE.exists():
                ASSET_CACHE.unlink()
            with assets_lock:
                assets = {}

            with update_status_lock:
                update_status.update({
                    'running': True,
                    'message': '本地索引已清空，正在重新获取腾讯与 CommunityDragon 数据…',
                    'updated_at': time.time()
                })

            ok = _update_assets_impl(False, cancel_event=stop_event)
            if ok:
                with assets_lock:
                    count = len(assets)
                message = f'海克斯索引已清空并重新建立，共 {count} 条。'
            else:
                message = '本地索引已清空，但数据源请求或校验失败；索引保持为空，请检查网络后重试。'
        except Exception as exc:
            log.exception('清空并重建海克斯索引失败')
            ok = False
            message = f'清空或重建索引失败：{type(exc).__name__}: {exc}'
        finally:
            _asset_update_mutex.release()
            with update_status_lock:
                update_status.update({
                    'running': False,
                    'message': message,
                    'updated_at': time.time(),
                    'ok': ok
                })

    try:
        threading.Thread(
            target=worker,
            daemon=True,
            name='ResetAssetUpdater'
        ).start()
    except Exception as exc:
        _asset_update_mutex.release()
        message = f'无法启动海克斯索引重建线程：{type(exc).__name__}: {exc}'
        log.exception('启动海克斯索引重建线程失败')
        with update_status_lock:
            update_status.update({
                'running': False,
                'message': message,
                'updated_at': time.time(),
                'ok': False
            })
        return jsonify({'ok': False, 'running': False, 'message': message}), 500
    return jsonify({
        'ok': True,
        'running': True,
        'message': '已开始清空并重新建立海克斯索引'
    })


@app.get('/api/update-status')
def api_update_status():
    with update_status_lock: result=dict(update_status)
    return jsonify(result)

@app.get('/asset/hex/<aid>.png')
def hex_asset(aid):
    p=ICON_DIR/f'{aid}.png'
    if p.is_file(): return send_from_directory(ICON_DIR,p.name)
    return ('',404)
@app.get('/asset/screenshot/<path:filename>')
def screenshot_asset(filename):
    p = screenshot_dir() / Path(filename).name
    if p.is_file():
        return send_from_directory(p.parent, p.name)
    return ('', 404)



# Global hotkey + frozen-frame selection UI (Windows).
# Only F1 is registered as a global hotkey.

class ScreenshotSelector:
    def __init__(self):
        self.active = False
        self.root = None
        self.image = None
        self.tkimg = None
        self.canvas = None
        self.start = None
        self.rect = None
        self.size_text = None

        self._lock = threading.RLock()
        self.cancel_requested = threading.Event()

        # 当前截图线程
        self.thread = None

        # 截图任务代次，防止旧任务影响新任务
        self._generation = 0

    def toggle(self):
        """F1：未截图则开始；截图中则取消。"""

        with self._lock:
            # F1 回调可能与注销热键同时发生；停止标记在同一把锁的保护下
            # 阻止任何新的截图线程进入，已进入的任务由 cancel() 收尾。
            if stop_event.is_set():
                return
            # 只有确认旧线程已经退出，才允许释放线程引用并启动新任务。
            if self.thread is not None and not self.thread.is_alive():
                if self.active:
                    log.debug(
                        '[截图调试] 检测到截图状态残留，自动重置'
                    )
                self.active = False
                self.root = None
                self.tkimg = None
                self.canvas = None
                self.rect = None
                self.size_text = None
                self.start = None
                self.image = None
                self.thread = None
                self.cancel_requested.clear()

            if self.thread is not None and self.thread.is_alive():
                if self.active:
                    self.cancel_requested.set()
                    log.debug("F1 已触发：取消截图任务")
                else:
                    log.debug("截图任务正在完成收尾，暂不启动新任务")
                return

            # 启动新截图任务
            self.active = True
            self.cancel_requested.clear()
            self._generation += 1
            generation = self._generation

            thread = threading.Thread(
                target=self.begin,
                args=(generation,),
                daemon=True,
                name='ScreenshotSelector'
            )

            self.thread = thread

            try:
                thread.start()
                log.debug("F1 已触发：启动截图任务，任务编号=%s", generation)
            except Exception:
                self.active = False
                self.thread = None
                self.cancel_requested.clear()
                log.exception('截图线程启动失败')

    def capture(self):
        """捕获整个虚拟桌面。"""
        import mss

        with mss.mss() as sct:
            mon = sct.monitors[0]
            raw = sct.grab(mon)
            img = Image.frombytes(
                'RGB',
                raw.size,
                raw.rgb
            )
            return img, mon

    def begin(self, generation):
        """在独立线程创建截图窗口。"""

        root = None

        try:
            if os.name != 'nt':
                log.warning('全局截图热键只支持 Windows')
                return

            log.debug(
                '[截图调试] 截图线程开始运行，任务编号=%s',
                generation
            )

            # 捕获当前屏幕画面
            try:
                ctypes.windll.dwmapi.DwmFlush()
            except Exception:
                pass

            time.sleep(0.03)

            log.debug('[截图调试] 开始捕获屏幕')

            img, mon = self.capture()

            log.debug(
                '[截图调试] 屏幕捕获完成：%dx%d',
                img.width,
                img.height
            )

            # 捕获过程中如果收到取消请求，则不再创建窗口。
            if self.cancel_requested.is_set():
                log.debug('[截图调试] 屏幕捕获后收到取消请求')
                return

            with self._lock:
                if generation != self._generation or not self.active:
                    log.debug('[截图调试] 截图任务已失效，不再创建窗口')
                    return

                self.image = img

            import tkinter as tk

            root = tk.Tk()

            root.overrideredirect(True)
            root.attributes('-topmost', True)
            root.configure(bg='black')

            root.geometry(
                f"{img.width}x{img.height}"
                f"+{mon['left']}+{mon['top']}"
            )

            tkimg = ImageTk.PhotoImage(img)

            canvas = tk.Canvas(
                root,
                width=img.width,
                height=img.height,
                highlightthickness=0,
                cursor='crosshair'
            )

            canvas.pack(fill='both', expand=True)

            canvas.create_image(
                0,
                0,
                anchor='nw',
                image=tkimg
            )

            with self._lock:
                if generation != self._generation or not self.active:
                    try:
                        root.destroy()
                    except Exception:
                        pass
                    return

                self.root = root
                self.tkimg = tkimg
                self.canvas = canvas

            canvas.bind(
                '<ButtonPress-1>',
                self.on_down
            )

            canvas.bind(
                '<B1-Motion>',
                self.on_move
            )

            canvas.bind(
                '<ButtonRelease-1>',
                lambda e: self.on_up(e, generation)
            )

            log.debug(
                '[截图调试] 截图框已创建，等待用户选择区域'
            )

            # 不绑定 ESC。
            # 再次按 F1 请求取消。
            root.after(
                100,
                lambda: self.poll_cancel(generation)
            )

            root.mainloop()

        except Exception as e:
            log.exception("截图任务异常退出：%s", e)

        finally:
            # 无论正常结束还是异常退出，都必须复位状态。
            self.finish(generation)

            log.debug(
                '[截图调试] 截图任务结束，任务编号=%s',
                generation
            )

    def poll_cancel(self, generation):
        """由 Tk 主循环定期检查取消请求。"""

        with self._lock:
            if generation != self._generation:
                return

            if not self.active:
                return

            root = self.root

        if root is None:
            return

        if self.cancel_requested.is_set():
            log.debug('[截图调试] 检测到取消请求，关闭截图框')
            self.finish(generation)
            return

        try:
            root.after(
                100,
                lambda: self.poll_cancel(generation)
            )
        except Exception:
            log.debug('[截图调试] 截图窗口已关闭')

    def on_down(self, e):
        if self.canvas is None:
            return

        self.start = (e.x, e.y)

        if self.rect is not None:
            self.canvas.delete(self.rect)

        if self.size_text is not None:
            self.canvas.delete(self.size_text)

        self.rect = self.canvas.create_rectangle(
            e.x,
            e.y,
            e.x,
            e.y,
            outline='#FF3030',
            width=3
        )

        self.size_text = self.canvas.create_text(
            e.x + 6,
            e.y + 6,
            anchor='nw',
            fill='white',
            font=('Microsoft YaHei', 12),
            text='0 × 0'
        )

    def on_move(self, e):
        if self.start is None or self.canvas is None:
            return

        x1, y1 = self.start
        x2, y2 = e.x, e.y

        self.canvas.coords(
            self.rect,
            x1,
            y1,
            x2,
            y2
        )

        self.canvas.coords(
            self.size_text,
            min(x1, x2) + 6,
            min(y1, y2) + 6
        )

        self.canvas.itemconfigure(
            self.size_text,
            text=f'{abs(x2 - x1)} × {abs(y2 - y1)}'
        )

    def on_up(self, e, generation=None):
        if self.start is None or self.image is None:
            return

        if generation is None:
            generation = self._generation

        x1, y1 = self.start
        x2, y2 = e.x, e.y

        box = (
            min(x1, x2),
            min(y1, y2),
            max(x1, x2),
            max(y1, y2)
        )

        # 保存截图所需图像引用
        img = self.image

        # 先关闭截图框
        self.finish(generation)

        if (
            box[2] - box[0] < 5
            or box[3] - box[1] < 5
        ):

            return

        try:
            crop = img.crop(box)

            folder = screenshot_dir()
            # 目录可能在程序运行期间被手动删除；只在实际保存截图时按需重建。
            folder.mkdir(parents=True, exist_ok=True)

            stamp = (
                datetime.now().strftime('%Y%m%d_%H%M%S_')
                + f'{int(datetime.now().microsecond / 1000):03d}'
            )

            path = folder / f'GameShot_{stamp}.png'

            crop.save(path, 'PNG')


        except Exception as ex:
            log.exception('保存截图失败：%s', ex)

    def finish(self, generation=None):
        """关闭当前选择窗口并恢复 F1 的下一次启动能力。"""

        with self._lock:
            # 防止旧截图任务关闭新截图任务的窗口。
            if generation is not None and generation != self._generation:
                return

            root = self.root

            self.root = None
            self.tkimg = None
            self.canvas = None
            self.rect = None
            self.size_text = None
            self.start = None
            self.image = None

            self.active = False
            # 保留线程引用，直到下一次 F1 确认该线程已真正退出。
            self.cancel_requested.clear()

        if root is not None:
            try:
                root.quit()
            except Exception:
                pass

            try:
                root.destroy()
            except Exception:
                pass

    def cancel(self):
        """保留接口，但不绑定全局 ESC。"""

        with self._lock:
            if not self.active:
                return

            self.cancel_requested.set()




selector = ScreenshotSelector()
F1_HOTKEY_REGISTERED = False
F1_HOTKEY_ERROR = ''
F1_HOTKEY_HANDLE = None


def start_hotkey():
    """仅在管理员进程中注册 F1；注册失败时明确报告，不静默降级。"""
    global F1_HOTKEY_REGISTERED, F1_HOTKEY_ERROR, F1_HOTKEY_HANDLE

    F1_HOTKEY_REGISTERED = False
    F1_HOTKEY_ERROR = ''
    F1_HOTKEY_HANDLE = None

    if os.name != 'nt':
        return True
    if stop_event.is_set():
        F1_HOTKEY_ERROR = 'LOL Hex 正在停止，拒绝注册 F1 热键'
        return False

    try:
        if not ctypes.windll.shell32.IsUserAnAdmin():
            raise PermissionError('LOL Hex 当前不是 Windows 管理员进程，不能启用游戏内 F1 截图')

        import keyboard

        F1_HOTKEY_HANDLE = keyboard.add_hotkey(
            'F1',
            selector.toggle,
            suppress=True,
            trigger_on_release=False
        )
        if F1_HOTKEY_HANDLE is None:
            raise RuntimeError('keyboard 未返回有效的 F1 热键注册句柄')

        F1_HOTKEY_REGISTERED = True
        log.info('全局热键已启用：F1 开始/取消截图')
        return True

    except Exception as e:
        F1_HOTKEY_ERROR = f'{type(e).__name__}: {e}'
        log.exception('F1 全局热键注册失败：%s', e)
        return False


def _shutdown_threads_to_join(background_threads, selector_thread=None):
    """Hex 后台工作线程均为 daemon；关闭时通知退出，但不等待它们完成。"""
    # 保留此 helper 作为生命周期策略的集中定义，便于测试确保任何工作线程
    # （包括 LCU、游戏状态和截图线程）都不会阻塞主进程退出。
    return []


def main():
    global HTTP_SERVER, F1_HOTKEY_HANDLE, F1_HOTKEY_REGISTERED
    # 必须在任何运行期文件操作、日志线程、后台任务、F1 和 HTTP 端口之前取得锁。
    if not acquire_single_instance_mutex():
        return EXIT_ALREADY_RUNNING

    try:
        initialize_runtime_resources()
        # 战绩条自动刷新线程必须在取得单实例锁并完成运行期初始化后启动。
        start_bar_worker()

        # Windows 控制台：关闭 QuickEdit，避免误操作导致日志输出暂停
        if os.name == 'nt':
            try:
                kernel32 = ctypes.windll.kernel32
                handle = kernel32.GetStdHandle(-11)

                mode = ctypes.c_uint()
                if kernel32.GetConsoleMode(handle, ctypes.byref(mode)):
                    new_mode = mode.value & ~0x0040  # 关闭 QuickEdit
                    new_mode |= 0x0080  # 启用扩展控制台标志
                    if not kernel32.SetConsoleMode(handle, new_mode):
                        error_code = kernel32.GetLastError()
                        log.debug('设置控制台模式失败，Windows 错误码：%s', error_code)
            except Exception as e:
                log.debug('设置控制台模式失败：%s', e)

        screenshot_folder = screenshot_dir()
        cleanup_legacy_processed_directory()
        log.info('lol_hex_display 启动；截图目录：%s', screenshot_folder)
        background_threads = []
        for target, name in (
            (screenshot_watcher, 'ScreenshotWatcher'),
            (asset_worker, 'AssetUpdater'),
            (lcu_recognition_worker, 'LcuRecognition'),
            (gameflow_worker, 'GameflowWatcher'),
        ):
            thread = threading.Thread(target=target, daemon=True, name=name)
            thread.start()
            background_threads.append(thread)

        if os.name == 'nt' and not start_hotkey():
            log.critical('F1 截图热键未能注册，LOL Hex 不会以不完整状态启动：%s', F1_HOTKEY_ERROR)
            raise RuntimeError('F1 截图热键注册失败：' + F1_HOTKEY_ERROR)

        cfg = read_config()
        host = cfg.get('host', '127.0.0.1')
        port = int(cfg.get('port', '8767'))
        log.info('管理页：http://%s:%d/ | OBS 展示页：http://%s:%d/display', host, port, host, port)

        from werkzeug.serving import make_server
        # 先确认 HTTP 服务成功绑定端口，再公布本进程身份，避免主项目捕获到
        # 尚未成功启动服务的 PID。
        HTTP_SERVER = make_server(host, port, app, threaded=True)
        write_pid_file()
        HTTP_SERVER.serve_forever()
    finally:
        # 无论初始化、热键注册、端口绑定还是服务运行阶段发生异常，都统一回收已启动资源。
        # 先关闭任务入口，再通知现有任务退出，避免收尾期间又创建新的截图线程。
        stop_event.set()

        if os.name == 'nt' and F1_HOTKEY_HANDLE is not None:
            try:
                import keyboard
                keyboard.remove_hotkey(F1_HOTKEY_HANDLE)
                log.debug('F1 全局热键已注销')
            except Exception:
                log.exception('注销 F1 全局热键失败')
            finally:
                F1_HOTKEY_HANDLE = None
                F1_HOTKEY_REGISTERED = False

        try:
            selector.cancel()
        except Exception:
            log.exception('取消截图选择器失败')

        # 所有 Hex 后台工作线程均为 daemon。stop_event 已通知它们停止，
        # 不再 join LCU、游戏状态、截图选择器或资源更新线程，避免网络请求、
        # WMI/LCU 查询和截图收尾把模块关闭拖到数秒甚至超时。
        with manual_update_lock:
            pending_asset_updates = sum(
                1 for thread in manual_update_threads if thread.is_alive()
            )
        selector_thread = getattr(selector, 'thread', None)
        background = background_threads if 'background_threads' in locals() else ()
        pending_workers = sum(
            1 for thread in _shutdown_threads_to_join(background, selector_thread)
            if thread.is_alive()
        )
        if pending_asset_updates or pending_workers:
            log.info(
                "关闭时不等待后台任务：资源更新=%d，其他工作线程=%d",
                pending_asset_updates,
                pending_workers,
            )

        try:
            stop_bar_worker()
        except Exception:
            log.exception('停止战绩条后台线程失败')

        try:
            if HTTP_SERVER is not None:
                HTTP_SERVER.server_close()
        except Exception:
            log.exception('关闭 Hex HTTP 服务失败')
        HTTP_SERVER = None

        log.info('Hex 管理员进程退出清理完成')

        # 先完成日志线程收尾，再释放单实例互斥锁；PID 文件必须最后删除。
        # Go 管理器以 PID 文件消失作为“进程已完成清理”的确认信号，
        # 从而避免 HTTP 已关闭、旧进程仍持锁时立即启动新实例。
        stop_async_logging(timeout=0.2)
        release_single_instance_mutex()
        remove_pid_file()

if __name__ == "__main__":
    if check_admin_privileges():
        sys.exit(main())
    else:
        # 提权成功时由新的管理员进程接管；用户取消必须向主程序返回非零状态。
        sys.exit(0 if ADMIN_LAUNCH_RESULT == "handoff" else (1223 if ADMIN_LAUNCH_RESULT == "cancelled" else 1))
