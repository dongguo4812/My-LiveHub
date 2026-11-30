#!/usr/bin/env python3
"""Download versioned TFT rank and current-set augment assets for local bundling."""

from __future__ import annotations

import json
import re
import sys
import urllib.error
import urllib.request
from datetime import datetime, timezone
from pathlib import Path
from urllib.parse import quote

ROOT = Path(__file__).resolve().parents[2]
PUBLIC = ROOT / "app" / "frontend" / "public" / "assets" / "tft"
AUGMENT_SOURCE = "https://raw.communitydragon.org/latest/cdragon/tft/zh_cn.json"
VERSIONS_SOURCE = "https://ddragon.leagueoflegends.com/api/versions.json"
RANK_LOCALE = "zh_CN"
TIERS = {
    "IRON": "坚韧黑铁",
    "BRONZE": "英勇黄铜",
    "SILVER": "不屈白银",
    "GOLD": "荣耀黄金",
    "PLATINUM": "华贵铂金",
    "EMERALD": "流光翡翠",
    "DIAMOND": "璀璨钻石",
    "MASTER": "超凡大师",
    "GRANDMASTER": "傲世宗师",
    "CHALLENGER": "最强王者",
}


def fetch_json(url: str) -> object:
    request = urllib.request.Request(url, headers={"User-Agent": "My-LiveHub-TFT-AssetBuilder/1.0"})
    with urllib.request.urlopen(request, timeout=60) as response:
        return json.loads(response.read().decode("utf-8"))


def fetch_bytes(url: str) -> bytes:
    request = urllib.request.Request(url, headers={"User-Agent": "My-LiveHub-TFT-AssetBuilder/1.0"})
    with urllib.request.urlopen(request, timeout=45) as response:
        return response.read()


def safe_slug(value: str) -> str:
    value = re.sub(r"[^A-Za-z0-9._-]+", "-", value).strip("-")
    return value[:120] or "unknown"


def cdragon_icon_urls(icon: str) -> list[str]:
    path = icon.strip().replace("\\", "/")
    urls: list[str] = []
    marker = "/lol-game-data/assets/"
    if marker in path:
        relative = path.split(marker, 1)[1]
        if relative.lower().endswith(".tex"):
            relative = relative[:-4] + ".png"
        urls.append(
            "https://raw.communitydragon.org/latest/plugins/rcp-be-lol-game-data/global/default/"
            + quote(relative.lower(), safe="/._-")
        )
    else:
        path = path.lstrip("/")
        if path.lower().startswith("game/"):
            path = path[5:]
        if not path.lower().startswith("assets/"):
            path = "assets/" + path
        path = path.lower()
        if path.endswith(".tex"):
            path = path[:-4] + ".png"
        urls.append("https://raw.communitydragon.org/latest/game/" + quote(path, safe="/._-"))
    return urls


def download_image(urls: list[str], destination: Path) -> bool:
    for url in urls:
        try:
            data = fetch_bytes(url)
            if not data.startswith(b"\x89PNG\r\n\x1a\n"):
                continue
            destination.parent.mkdir(parents=True, exist_ok=True)
            destination.write_bytes(data)
            return True
        except (urllib.error.URLError, TimeoutError, OSError):
            continue
    return False


def build_rank_assets() -> dict[str, object]:
    versions = fetch_json(VERSIONS_SOURCE)
    if not isinstance(versions, list) or not versions:
        raise RuntimeError("Data Dragon version list is unavailable")
    version = str(versions[0])
    source = f"https://ddragon.leagueoflegends.com/cdn/{version}/data/{RANK_LOCALE}/tft-regalia.json"
    payload = fetch_json(source)
    data = payload.get("data") if isinstance(payload, dict) else None
    if not isinstance(data, dict):
        raise RuntimeError("Data Dragon tft-regalia schema is unavailable")
    queues = ["RANKED_TFT", "RANKED_TFT_DOUBLE_UP"]
    rank_root = PUBLIC / "rank"
    manifest: dict[str, object] = {"source": source, "data_dragon_version": version, "tiers": {}}
    for tier, chinese_name in TIERS.items():
        filenames: list[str] = []
        for queue in queues:
            queue_data = data.get(queue)
            tier_data = queue_data.get(tier.title()) if isinstance(queue_data, dict) else None
            image = tier_data.get("image") if isinstance(tier_data, dict) else None
            filename = image.get("full") if isinstance(image, dict) else None
            if isinstance(filename, str) and filename:
                url = f"https://ddragon.leagueoflegends.com/cdn/{version}/img/tft-regalia/{quote(filename)}"
                target = rank_root / queue.lower() / f"{tier.lower()}.png"
                if not download_image([url], target):
                    raise RuntimeError(f"failed to download rank asset: {url}")
                filenames.append(target.relative_to(PUBLIC).as_posix())
            else:
                raise RuntimeError(f"Data Dragon is missing {queue}/{tier} rank emblem")
        manifest["tiers"][tier] = {"name_zh": chinese_name, "solo": filenames[0], "double_up": filenames[1]}
    return manifest


def build_augment_assets() -> dict[str, object]:
    payload = fetch_json(AUGMENT_SOURCE)
    if not isinstance(payload, dict):
        raise RuntimeError("CommunityDragon TFT payload is not an object")
    set_data = payload.get("setData")
    items = payload.get("items")
    if not isinstance(set_data, list) or not isinstance(items, list):
        raise RuntimeError("CommunityDragon TFT schema changed: setData/items missing")
    numbered = [item for item in set_data if isinstance(item, dict) and isinstance(item.get("number"), (int, float))]
    if not numbered:
        raise RuntimeError("CommunityDragon has no numbered TFT set metadata")
    current_number = max(int(item["number"]) for item in numbered)
    current_sets = [item for item in numbered if int(item["number"]) == current_number]
    augment_ids: set[str] = set()
    set_names: set[str] = set()
    for current in current_sets:
        set_names.add(str(current.get("name") or f"Set{current_number}"))
        values = current.get("augments")
        if isinstance(values, list):
            augment_ids.update(value for value in values if isinstance(value, str) and value)
    item_map = {
        str(item.get("apiName")): item
        for item in items
        if isinstance(item, dict) and item.get("apiName")
    }
    output: list[dict[str, object]] = []
    asset_dir = PUBLIC / "augments" / f"set{current_number}"
    missing = 0
    for api_name in sorted(augment_ids):
        item = item_map.get(api_name)
        if not item:
            missing += 1
            continue
        name = str(item.get("name") or "").strip()
        icon = str(item.get("icon") or "").strip()
        if not name or not icon:
            missing += 1
            continue
        filename = safe_slug(api_name) + ".png"
        destination = asset_dir / filename
        downloaded = download_image(cdragon_icon_urls(icon), destination)
        if not downloaded:
            missing += 1
        output.append({
            "api_name": api_name,
            "name": name,
            "description": str(item.get("desc") or ""),
            "icon": destination.relative_to(PUBLIC).as_posix() if downloaded else "",
        })
    if not output:
        raise RuntimeError("no current-set augments were resolved; refusing to write an empty catalogue")
    if missing:
        raise RuntimeError(f"{missing} current-set augments have missing names or local icons; refusing to publish an incomplete catalogue")
    return {
        "source": AUGMENT_SOURCE,
        "set_number": current_number,
        "set_names": sorted(set_names),
        "generated_at": datetime.now(timezone.utc).isoformat(),
        "augment_count": len(output),
        "missing_asset_count": missing,
        "augments": output,
    }


def main() -> int:
    PUBLIC.mkdir(parents=True, exist_ok=True)
    rank_manifest = build_rank_assets()
    augment_manifest = build_augment_assets()
    unranked = PUBLIC / "rank" / "unranked.svg"
    unranked.parent.mkdir(parents=True, exist_ok=True)
    unranked.write_text(
        '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 128 128">'
        '<circle cx="64" cy="64" r="55" fill="#303744" stroke="#8993a3" stroke-width="5"/>'
        '<path d="M36 64h56" stroke="#d7dce5" stroke-width="9" stroke-linecap="round"/>'
        '<path d="M64 24v80" stroke="#d7dce5" stroke-width="4" opacity=".25"/>'
        '</svg>',
        encoding="utf-8",
    )
    (PUBLIC / "rank" / "manifest.json").write_text(
        json.dumps(rank_manifest, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
    )
    (PUBLIC / "augments" / "manifest.json").write_text(
        json.dumps(augment_manifest, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
    )
    print(
        f"Generated TFT assets: set={augment_manifest['set_number']}, "
        f"augments={augment_manifest['augment_count']}, "
        f"missing_icons={augment_manifest['missing_asset_count']}"
    )
    print("Review generated assets, then commit app/frontend/public/assets/tft/")
    return 0


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except Exception as error:
        print(f"TFT asset generation failed: {error}", file=sys.stderr)
        raise SystemExit(1)
