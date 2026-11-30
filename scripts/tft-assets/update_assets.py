#!/usr/bin/env python3
"""Download versioned TFT rank and current-set augment assets for local bundling."""

from __future__ import annotations

import io
import json
import os
import re
import sys
import tarfile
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


def _find_archive_member(archive: tarfile.TarFile, suffix: str) -> tarfile.TarInfo | None:
    normalized = suffix.replace(chr(92), "/").lower().lstrip("/")
    matches = [
        member for member in archive.getmembers()
        if member.isfile() and member.name.replace(chr(92), "/").lower().endswith(normalized)
    ]
    return sorted(matches, key=lambda member: (member.name.count("/"), len(member.name)))[0] if matches else None


def _load_regalia_from_archive(version: str) -> tuple[dict[str, object], tarfile.TarFile, io.BytesIO]:
    url = f"https://ddragon.leagueoflegends.com/cdn/dragontail-{quote(version)}.tgz"
    archive_bytes = io.BytesIO(fetch_bytes(url))
    archive = tarfile.open(fileobj=archive_bytes, mode="r:gz")
    locales = ("zh_cn", "zh-cn", "en_us", "en-us")
    member = None
    for locale in locales:
        member = _find_archive_member(archive, f"data/{locale}/tft-regalia.json")
        if member:
            break
    if not member:
        archive.close()
        raise RuntimeError(
            "TFT 19.1+ Data Dragon archive has no recognized data/<locale>/tft-regalia.json; "
            "Riot's published migration notes do not yet define a replacement regalia schema"
        )
    stream = archive.extractfile(member)
    if stream is None:
        archive.close()
        raise RuntimeError(f"cannot read regalia metadata from {member.name}")
    payload = json.loads(stream.read().decode("utf-8"))
    data = payload.get("data") if isinstance(payload, dict) else None
    if not isinstance(data, dict):
        archive.close()
        raise RuntimeError(f"unsupported TFT regalia metadata schema in {member.name}")
    return data, archive, archive_bytes


def build_rank_assets() -> dict[str, object]:
    tft_version = os.environ.get("MYLIVEHUB_TFT_DDRAGON_VERSION", "").strip()
    archive = None
    archive_bytes = None
    if tft_version:
        data, archive, archive_bytes = _load_regalia_from_archive(tft_version)
        version = tft_version
        source = f"https://ddragon.leagueoflegends.com/cdn/dragontail-{quote(version)}.tgz"
        source_format = "tft-unreal-archive"
    else:
        versions = fetch_json(VERSIONS_SOURCE)
        if not isinstance(versions, list) or not versions:
            raise RuntimeError("Data Dragon version list is unavailable")
        version = str(versions[0])
        major = version.split(".", 1)[0]
        if not major.isdigit() or int(major) >= 19:
            raise RuntimeError(
                "Data Dragon versions.json is not a TFT patch index. "
                "For TFT 19.1+ set MYLIVEHUB_TFT_DDRAGON_VERSION to the exact TFT patch "
                "published by Riot; do not infer it from the League of Legends version list."
            )
        legacy_source = f"https://ddragon.leagueoflegends.com/cdn/{version}/data/{RANK_LOCALE}/tft-regalia.json"
        try:
            payload = fetch_json(legacy_source)
            data = payload.get("data") if isinstance(payload, dict) else None
            if not isinstance(data, dict):
                raise RuntimeError("legacy tft-regalia schema is unavailable")
            source = legacy_source
            source_format = "legacy-versioned-json"
        except Exception as legacy_error:
            # From TFT 19.1 onward the patch cadence and package are TFT-owned.
            # Keep the version-list candidate, but read its standalone archive
            # when the old per-locale JSON endpoint no longer exists.
            try:
                data, archive, archive_bytes = _load_regalia_from_archive(version)
                source = f"https://ddragon.leagueoflegends.com/cdn/dragontail-{quote(version)}.tgz"
                source_format = "archive-fallback"
            except Exception as archive_error:
                raise RuntimeError(
                    f"neither legacy regalia JSON nor the TFT archive could be read for {version}: "
                    f"legacy={legacy_error}; archive={archive_error}"
                ) from archive_error

    queues = ["RANKED_TFT", "RANKED_TFT_DOUBLE_UP"]
    rank_root = PUBLIC / "rank"
    manifest: dict[str, object] = {
        "source": source,
        "data_dragon_version": version,
        "source_format": source_format,
        "tiers": {},
    }
    try:
        for tier, chinese_name in TIERS.items():
            filenames: list[str] = []
            for queue in queues:
                queue_data = data.get(queue)
                tier_data = queue_data.get(tier.title()) if isinstance(queue_data, dict) else None
                image = tier_data.get("image") if isinstance(tier_data, dict) else None
                filename = image.get("full") if isinstance(image, dict) else None
                if not isinstance(filename, str) or not filename:
                    raise RuntimeError(f"Data Dragon is missing {queue}/{tier} rank emblem")
                target = rank_root / queue.lower() / f"{tier.lower()}.png"
                if archive is not None:
                    group = image.get("group") if isinstance(image, dict) else None
                    group = group if isinstance(group, str) and group else "tft-regalia"
                    member = _find_archive_member(archive, f"img/{group}/{filename}")
                    stream = archive.extractfile(member) if member else None
                    image_bytes = stream.read() if stream else b""
                    if not image_bytes.startswith(bytes.fromhex("89504e470d0a1a0a")):
                        raise RuntimeError(f"TFT Unreal archive is missing rank image img/{group}/{filename}")
                    target.parent.mkdir(parents=True, exist_ok=True)
                    target.write_bytes(image_bytes)
                else:
                    url = f"https://ddragon.leagueoflegends.com/cdn/{version}/img/tft-regalia/{quote(filename)}"
                    if not download_image([url], target):
                        raise RuntimeError(f"failed to download rank asset: {url}")
                filenames.append(target.relative_to(PUBLIC).as_posix())
            manifest["tiers"][tier] = {
                "name_zh": chinese_name,
                "solo": filenames[0],
                "double_up": filenames[1],
            }
    finally:
        if archive is not None:
            archive.close()
        if archive_bytes is not None:
            archive_bytes.close()
    return manifest


def _archive_json(archive: tarfile.TarFile, filename: str) -> tuple[dict[str, object], str] | None:
    for locale in ("zh_cn", "zh-cn", "en_us", "en-us"):
        member = _find_archive_member(archive, f"data/{locale}/{filename}")
        if member is None:
            continue
        stream = archive.extractfile(member)
        if stream is None:
            continue
        payload = json.loads(stream.read().decode("utf-8"))
        if isinstance(payload, dict) and isinstance(payload.get("data"), dict):
            return payload, member.name
        raise RuntimeError(f"unsupported Data Dragon {filename} schema in {member.name}")
    return None


def build_augment_assets(rank_manifest: dict[str, object] | None = None) -> dict[str, object]:
    version = str((rank_manifest or {}).get("data_dragon_version") or "")
    version_major = int(version.split(".", 1)[0]) if version and version.split(".", 1)[0].isdigit() else 0
    if version_major >= 19:
        archive_url = f"https://ddragon.leagueoflegends.com/cdn/dragontail-{quote(version)}.tgz"
        archive_bytes = io.BytesIO(fetch_bytes(archive_url))
        archive = tarfile.open(fileobj=archive_bytes, mode="r:gz")
        try:
            result = _archive_json(archive, "tft-augments.json")
            if result is None:
                raise RuntimeError(
                    "TFT 19.x archive does not contain data/<locale>/tft-augments.json; "
                    "the new augment schema needs an explicit adapter"
                )
            payload, member_name = result
            data = payload["data"]
            output: list[dict[str, object]] = []
            missing = 0
            asset_dir = PUBLIC / "augments" / f"set{version_major}"
            for key, raw_item in data.items():
                if not isinstance(raw_item, dict):
                    continue
                api_name = str(raw_item.get("id") or key).strip()
                name = str(raw_item.get("name") or "").strip()
                image = raw_item.get("image")
                image = image if isinstance(image, dict) else {}
                filename = str(image.get("full") or "").strip()
                group = str(image.get("group") or "tft-augment").strip()
                if not api_name or not name:
                    missing += 1
                    continue

                icon_path = ""
                if filename:
                    member = _find_archive_member(archive, f"img/{group}/{filename}")
                    stream = archive.extractfile(member) if member else None
                    image_bytes = stream.read() if stream else b""
                    if image_bytes.startswith(bytes.fromhex("89504e470d0a1a0a")):
                        target = asset_dir / (safe_slug(api_name) + ".png")
                        target.parent.mkdir(parents=True, exist_ok=True)
                        target.write_bytes(image_bytes)
                        icon_path = target.relative_to(PUBLIC).as_posix()
                    else:
                        missing += 1
                else:
                    # Riot documents empty image.full values for unavailable assets.
                    # Keep the augment's real ID/name and let the UI render text only.
                    missing += 1

                output.append({
                    "api_name": api_name,
                    "name": name,
                    "description": str(raw_item.get("desc") or raw_item.get("description") or ""),
                    "icon": icon_path,
                })
            if not output:
                raise RuntimeError("TFT 19.x tft-augments.json yielded no usable augment entries")
            # Missing optional images are reported in the manifest, not treated as
            # a schema failure: Riot explicitly allows empty image.full values.
            return {
                "source": archive_url + "#" + member_name,
                "data_dragon_version": version,
                "set_number": version_major,
                "set_names": [f"Set {version_major}"],
                "generated_at": datetime.now(timezone.utc).isoformat(),
                "augment_count": len(output),
                "missing_asset_count": missing,
                "augments": sorted(output, key=lambda item: str(item["api_name"])),
            }
        finally:
            archive.close()
            archive_bytes.close()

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


def validate_generated_assets(rank_manifest: dict[str, object], augment_manifest: dict[str, object]) -> dict[str, int]:
    """Validate all generated manifest references against files bundled by the frontend."""
    signature = bytes.fromhex("89504e470d0a1a0a")
    checked = 0
    missing = 0

    def check(relative: str, required: bool, label: str) -> None:
        nonlocal checked, missing
        if not relative:
            if required:
                raise RuntimeError(f"{label}: required asset path is empty")
            missing += 1
            return
        candidate = Path(relative)
        if candidate.is_absolute() or ".." in candidate.parts or "\\" in relative:
            raise RuntimeError(f"{label}: unsafe manifest path {relative!r}")
        target = PUBLIC / candidate
        if not target.is_file():
            raise RuntimeError(f"{label}: manifest asset does not exist: {relative}")
        checked += 1
        if target.suffix.lower() == ".png" and not target.read_bytes().startswith(signature):
            raise RuntimeError(f"{label}: invalid PNG file: {relative}")

    tiers = rank_manifest.get("tiers")
    if not isinstance(tiers, dict) or set(tiers) != set(TIERS):
        raise RuntimeError("rank manifest must contain exactly all supported TFT tiers")
    for tier, item in tiers.items():
        if not isinstance(item, dict) or not item.get("name_zh"):
            raise RuntimeError(f"rank manifest entry {tier} has no Chinese name")
        check(str(item.get("solo") or ""), True, f"rank/{tier}/solo")
        check(str(item.get("double_up") or ""), True, f"rank/{tier}/double_up")
    check("rank/unranked.svg", True, "rank/unranked")

    augments = augment_manifest.get("augments")
    if not isinstance(augments, list) or not augments:
        raise RuntimeError("augment manifest has no entries")
    seen: set[str] = set()
    for item in augments:
        if not isinstance(item, dict):
            raise RuntimeError("augment manifest contains a non-object entry")
        api_name = str(item.get("api_name") or "").strip()
        name = str(item.get("name") or "").strip()
        if not api_name or not name or api_name in seen:
            raise RuntimeError(f"augment manifest has empty or duplicate ID/name: {api_name!r}")
        seen.add(api_name)
        check(str(item.get("icon") or ""), False, f"augment/{api_name}")

    if augment_manifest.get("augment_count") != len(augments):
        raise RuntimeError("augment_count does not match actual manifest entry count")
    if augment_manifest.get("missing_asset_count") != missing:
        raise RuntimeError(
            f"missing_asset_count mismatch: declared={augment_manifest.get('missing_asset_count')}, actual={missing}"
        )
    return {"checked_file_count": checked, "augment_count": len(augments), "missing_asset_count": missing}


def main() -> int:
    PUBLIC.mkdir(parents=True, exist_ok=True)
    rank_manifest = build_rank_assets()
    augment_manifest = build_augment_assets(rank_manifest)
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
    validation = validate_generated_assets(rank_manifest, augment_manifest)
    rank_manifest["asset_validation"] = validation
    augment_manifest["asset_validation"] = validation
    (PUBLIC / "rank" / "manifest.json").write_text(
        json.dumps(rank_manifest, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
    )
    (PUBLIC / "augments" / "manifest.json").write_text(
        json.dumps(augment_manifest, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
    )
    print(
        f"Generated TFT assets: set={augment_manifest['set_number']}, "
        f"rank_tiers={len(rank_manifest['tiers'])}, augments={validation['augment_count']}, "
        f"checked_files={validation['checked_file_count']}, missing_icons={validation['missing_asset_count']}"
    )
    print("Review generated assets, then commit app/frontend/public/assets/tft/")
    return 0


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except Exception as error:
        print(f"TFT asset generation failed: {error}", file=sys.stderr)
        raise SystemExit(1)
