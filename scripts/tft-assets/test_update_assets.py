from __future__ import annotations

import importlib.util
import io
import json
import tarfile
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

SCRIPT = Path(__file__).with_name("update_assets.py")
SPEC = importlib.util.spec_from_file_location("tft_asset_builder", SCRIPT)
BUILDER = importlib.util.module_from_spec(SPEC)
assert SPEC and SPEC.loader
SPEC.loader.exec_module(BUILDER)


def make_archive(files: dict[str, bytes]) -> bytes:
    output = io.BytesIO()
    with tarfile.open(fileobj=output, mode="w:gz") as archive:
        for name, payload in files.items():
            info = tarfile.TarInfo(name)
            info.size = len(payload)
            archive.addfile(info, io.BytesIO(payload))
    return output.getvalue()


class TFTAssetBuilderTests(unittest.TestCase):
    def test_find_archive_member_is_case_insensitive_and_path_safe(self) -> None:
        payload = make_archive({"root/DATA/ZH_CN/tft-regalia.json": b'{"data":{}}'})
        with tarfile.open(fileobj=io.BytesIO(payload), mode="r:gz") as archive:
            member = BUILDER._find_archive_member(archive, "data/zh_cn/tft-regalia.json")
            self.assertIsNotNone(member)
            self.assertEqual(member.name, "root/DATA/ZH_CN/tft-regalia.json")
            self.assertIsNone(BUILDER._find_archive_member(archive, "data/en_us/missing.json"))

    def test_load_regalia_from_unreal_archive(self) -> None:
        regalia = {"type": "tft-regalia", "version": "19.1.0", "data": {"RANKED_TFT": {}}}
        payload = make_archive({
            "19.1.0/data/zh_cn/tft-regalia.json": json.dumps(regalia).encode("utf-8"),
        })
        with patch.object(BUILDER, "fetch_bytes", return_value=payload):
            data, archive, archive_bytes = BUILDER._load_regalia_from_archive("19.1.0")
        try:
            self.assertIn("RANKED_TFT", data)
        finally:
            archive.close()
            archive_bytes.close()

    def test_tft_19_augment_assets_use_standalone_ddragon_images(self) -> None:
        augment_data = {
            "type": "tft-augment",
            "version": "19.1.0",
            "data": {
                "DA_19_Augment_Test": {
                    "id": "DA_19_Augment_Test",
                    "name": "测试强化符文",
                    "desc": "测试描述",
                    "image": {"full": "DA_19_Augment_Test.png", "group": "tft-augment"},
                }
            },
        }
        archive_payload = make_archive({
            "19.1.0/data/zh_cn/tft-augments.json": json.dumps(augment_data, ensure_ascii=False).encode("utf-8"),
            "19.1.0/img/tft-augment/DA_19_Augment_Test.png": bytes.fromhex("89504e470d0a1a0a") + b"augment",
        })
        with tempfile.TemporaryDirectory() as temp_dir:
            with patch.object(BUILDER, "PUBLIC", Path(temp_dir)), patch.object(
                BUILDER, "fetch_bytes", return_value=archive_payload
            ):
                manifest = BUILDER.build_augment_assets({"data_dragon_version": "19.1.0"})
            self.assertEqual(manifest["set_number"], 19)
            self.assertEqual(manifest["augment_count"], 1)
            self.assertEqual(manifest["augments"][0]["api_name"], "DA_19_Augment_Test")
            self.assertTrue((Path(temp_dir) / "augments/set19/DA_19_Augment_Test.png").is_file())

    def test_lol_versions_index_is_not_accepted_as_tft_19_patch_index(self) -> None:
        with patch.object(BUILDER, "fetch_json", return_value=["19.1.0"]), patch.dict(
            "os.environ", {"MYLIVEHUB_TFT_DDRAGON_VERSION": ""}
        ):
            with self.assertRaisesRegex(RuntimeError, "not a TFT patch index"):
                BUILDER.build_rank_assets()

    def test_tft_19_keeps_augments_when_official_image_full_is_empty(self) -> None:
        augment_data = {
            "type": "tft-augment",
            "version": "19.1.0",
            "data": {
                "DA_19_Augment_WithIcon": {
                    "id": "DA_19_Augment_WithIcon",
                    "name": "有图标强化符文",
                    "image": {"full": "WithIcon.png", "group": "tft-augment"},
                },
                "DA_19_Augment_NoIcon": {
                    "id": "DA_19_Augment_NoIcon",
                    "name": "无图标强化符文",
                    "image": {"full": "", "group": "tft-augment"},
                },
            },
        }
        archive_payload = make_archive({
            "19.1.0/data/zh_cn/tft-augments.json": json.dumps(augment_data, ensure_ascii=False).encode("utf-8"),
            "19.1.0/img/tft-augment/WithIcon.png": bytes.fromhex("89504e470d0a1a0a") + b"augment",
        })
        with tempfile.TemporaryDirectory() as temp_dir:
            with patch.object(BUILDER, "PUBLIC", Path(temp_dir)), patch.object(
                BUILDER, "fetch_bytes", return_value=archive_payload
            ):
                manifest = BUILDER.build_augment_assets({"data_dragon_version": "19.1.0"})
            self.assertEqual(manifest["augment_count"], 2)
            self.assertEqual(manifest["missing_asset_count"], 1)
            entries = {item["api_name"]: item for item in manifest["augments"]}
            self.assertTrue(entries["DA_19_Augment_WithIcon"]["icon"])
            self.assertEqual(entries["DA_19_Augment_NoIcon"]["icon"], "")

    def test_rank_assets_use_standalone_group_full_without_spritesheets(self) -> None:
        files: dict[str, bytes] = {}
        queues: dict[str, dict[str, dict[str, object]]] = {}
        for queue in ("RANKED_TFT", "RANKED_TFT_DOUBLE_UP"):
            queues[queue] = {}
            for tier in BUILDER.TIERS:
                filename = f"{queue}_{tier}.png"
                queues[queue][tier.title()] = {
                    "image": {"full": filename, "group": "tft-regalia"}
                }
                files[f"img/tft-regalia/{filename}"] = bytes.fromhex("89504e470d0a1a0a") + b"test"
        archive_payload = make_archive(files)
        archive = tarfile.open(fileobj=io.BytesIO(archive_payload), mode="r:gz")
        archive_bytes = io.BytesIO(archive_payload)
        with tempfile.TemporaryDirectory() as temp_dir:
            with patch.object(BUILDER, "PUBLIC", Path(temp_dir)), patch.object(
                BUILDER,
                "_load_regalia_from_archive",
                return_value=({"RANKED_TFT": queues["RANKED_TFT"], "RANKED_TFT_DOUBLE_UP": queues["RANKED_TFT_DOUBLE_UP"]}, archive, archive_bytes),
            ), patch.dict("os.environ", {"MYLIVEHUB_TFT_DDRAGON_VERSION": "19.1.0"}):
                manifest = BUILDER.build_rank_assets()
            self.assertEqual(manifest["source_format"], "tft-unreal-archive")
            self.assertEqual(len(manifest["tiers"]), len(BUILDER.TIERS))
            self.assertTrue((Path(temp_dir) / "rank/ranked_tft/iron.png").is_file())
            self.assertTrue((Path(temp_dir) / "rank/ranked_tft_double_up/challenger.png").is_file())
        archive.close()
        archive_bytes.close()


    def test_validate_generated_assets_checks_paths_counts_and_pngs(self) -> None:
        with tempfile.TemporaryDirectory() as temp_dir:
            root = Path(temp_dir)
            with patch.object(BUILDER, "PUBLIC", root):
                tiers = {}
                for tier, chinese in BUILDER.TIERS.items():
                    solo = f"rank/solo/{tier.lower()}.png"
                    double = f"rank/double/{tier.lower()}.png"
                    tiers[tier] = {"name_zh": chinese, "solo": solo, "double_up": double}
                    for relative in (solo, double):
                        target = root / relative
                        target.parent.mkdir(parents=True, exist_ok=True)
                        target.write_bytes(bytes.fromhex("89504e470d0a1a0a") + b"test")
                (root / "rank").mkdir(exist_ok=True)
                (root / "rank/unranked.svg").write_text("<svg/>", encoding="utf-8")
                icon = root / "augments/set19/test.png"
                icon.parent.mkdir(parents=True, exist_ok=True)
                icon.write_bytes(bytes.fromhex("89504e470d0a1a0a") + b"test")
                rank = {"tiers": tiers}
                augments = {"augment_count": 2, "missing_asset_count": 1, "augments": [
                    {"api_name": "A", "name": "测试", "icon": "augments/set19/test.png"},
                    {"api_name": "B", "name": "无图标", "icon": ""},
                ]}
                self.assertEqual(BUILDER.validate_generated_assets(rank, augments),
                    {"checked_file_count": 22, "augment_count": 2, "missing_asset_count": 1})

    def test_validate_generated_assets_rejects_path_traversal(self) -> None:
        with tempfile.TemporaryDirectory() as temp_dir:
            with patch.object(BUILDER, "PUBLIC", Path(temp_dir)):
                tiers = {tier: {"name_zh": name, "solo": "../escape.png", "double_up": "missing.png"}
                    for tier, name in BUILDER.TIERS.items()}
                with self.assertRaisesRegex(RuntimeError, "unsafe manifest path"):
                    BUILDER.validate_generated_assets({"tiers": tiers},
                        {"augment_count": 1, "missing_asset_count": 0,
                         "augments": [{"api_name": "A", "name": "测试", "icon": ""}]})

if __name__ == "__main__":
    unittest.main()
