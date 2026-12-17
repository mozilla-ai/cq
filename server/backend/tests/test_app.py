"""Tests for the cq remote API endpoints."""

import asyncio
from collections.abc import Iterator
from pathlib import Path
from typing import Any

import pytest
from cq.store import StoreStats
from fastapi.testclient import TestClient

import cq_server.semsearch as semsearch
from cq_server.api.deps import require_api_key
from cq_server.app import app
from cq_server.repositories import ReviewRepository

TEST_USERNAME = "test-user"


@pytest.fixture()
def client(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> Iterator[TestClient]:
    monkeypatch.setenv("CQ_DB_PATH", str(tmp_path / "test.db"))
    monkeypatch.setenv("CQ_JWT_SECRET", "test-secret")
    monkeypatch.setenv("CQ_API_KEY_PEPPER", "test-pepper")
    app.dependency_overrides[require_api_key] = lambda: TEST_USERNAME
    with TestClient(app) as c:
        yield c
    app.dependency_overrides.pop(require_api_key, None)


@pytest.fixture()
def enforced_client(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> Iterator[TestClient]:
    """TestClient with real API key enforcement (no dep override)."""
    monkeypatch.setenv("CQ_DB_PATH", str(tmp_path / "test.db"))
    monkeypatch.setenv("CQ_JWT_SECRET", "test-secret")
    monkeypatch.setenv("CQ_API_KEY_PEPPER", "test-pepper")
    app.dependency_overrides.pop(require_api_key, None)
    with TestClient(app) as c:
        yield c


def _seed_user_and_login(
    client: TestClient,
    username: str = "alice",
    password: str = "secret123",
) -> str:
    from cq_server.auth import hash_password
    from cq_server.repositories import UserRepository

    users = UserRepository(client.app.state.database)
    asyncio.run(users.create(username, hash_password(password)))
    resp = client.post("/api/v1/auth/login", json={"username": username, "password": password})
    assert resp.status_code == 200
    return resp.json()["token"]


def _create_api_key_plaintext(client: TestClient, jwt_token: str, name: str = "test") -> str:
    resp = client.post(
        "/api/v1/users/me/api-keys",
        headers={"Authorization": f"Bearer {jwt_token}"},
        json={"name": name, "ttl": "30d"},
    )
    assert resp.status_code == 201
    return resp.json()["token"]


def _propose_payload(**overrides: Any) -> dict[str, Any]:
    defaults: dict[str, Any] = {
        "domains": ["databases", "performance"],
        "insight": {
            "summary": "Use connection pooling",
            "detail": "Database connections are expensive to create.",
            "action": "Configure a connection pool with a max size of 10.",
        },
    }
    return {**defaults, **overrides}


def _approve_unit(client: TestClient, unit_id: str) -> None:
    """Approve a unit by writing the review row directly, bypassing the auth flow."""
    reviews = ReviewRepository(client.app.state.database)
    asyncio.run(reviews.set_status(unit_id, "approved", "test-reviewer"))


class TestHealth:
    def test_health_returns_ok(self, client: TestClient) -> None:
        resp = client.get("/api/v1/health")
        assert resp.status_code == 200
        assert resp.json() == {"status": "ok"}


class TestNodeDiscovery:
    def test_well_known_returns_404(self, client: TestClient) -> None:
        resp = client.get("/.well-known/cq-node.json")
        assert resp.status_code == 404
        assert resp.headers["content-type"].startswith("application/json")


class TestPropose:
    def test_propose_creates_unit(self, client: TestClient) -> None:
        resp = client.post("/api/v1/knowledge", json=_propose_payload())
        assert resp.status_code == 201
        body = resp.json()
        assert body["id"].startswith("ku_")
        assert body["domains"] == ["databases", "performance"]
        assert body["insight"]["summary"] == "Use connection pooling"
        assert body["evidence"]["confidence"] == 0.5

    def test_propose_with_context(self, client: TestClient) -> None:
        payload = _propose_payload(
            context={"languages": ["python"], "frameworks": ["fastapi"]},
        )
        resp = client.post("/api/v1/knowledge", json=payload)
        assert resp.status_code == 201
        body = resp.json()
        assert "python" in body["context"]["languages"]
        assert "fastapi" in body["context"]["frameworks"]

    def test_propose_with_empty_domains_rejected(self, client: TestClient) -> None:
        payload = _propose_payload(domains=[])
        resp = client.post("/api/v1/knowledge", json=payload)
        assert resp.status_code == 422

    def test_propose_with_whitespace_only_domains_rejected(self, client: TestClient) -> None:
        payload = _propose_payload(domains=["  ", ""])
        resp = client.post("/api/v1/knowledge", json=payload)
        assert resp.status_code == 422

    def test_propose_normalizes_domains(self, client: TestClient) -> None:
        payload = _propose_payload(domains=["API", " Databases "])
        resp = client.post("/api/v1/knowledge", json=payload)
        assert resp.status_code == 201
        assert resp.json()["domains"] == ["api", "databases"]

    def test_propose_with_extensions(self, client: TestClient) -> None:
        payload = _propose_payload(extensions={"impl:severity": "high"})
        resp = client.post("/api/v1/knowledge", json=payload)
        assert resp.status_code == 201
        assert resp.json()["extensions"] == {"impl:severity": "high"}

    def test_propose_rejects_unnamespaced_extension_keys(self, client: TestClient) -> None:
        payload = _propose_payload(extensions={"bad-key": "value"})
        resp = client.post("/api/v1/knowledge", json=payload)
        assert resp.status_code == 422


class TestQuery:
    def _insert_unit(self, client: TestClient, **overrides: Any) -> dict[str, Any]:
        resp = client.post("/api/v1/knowledge", json=_propose_payload(**overrides))
        assert resp.status_code == 201
        body = resp.json()
        _approve_unit(client, body["id"])
        return body

    def test_query_returns_matching_units(self, client: TestClient) -> None:
        self._insert_unit(client, domains=["databases"])
        resp = client.get("/api/v1/knowledge", params={"domains": ["databases"]})
        assert resp.status_code == 200
        results = resp.json()["data"]
        assert len(results) == 1
        assert results[0]["domains"] == ["databases"]

    def test_query_returns_empty_for_no_match(self, client: TestClient) -> None:
        self._insert_unit(client, domains=["databases"])
        resp = client.get("/api/v1/knowledge", params={"domains": ["networking"]})
        assert resp.status_code == 200
        assert resp.json() == {"data": []}

    def test_query_response_uses_envelope_shape(self, client: TestClient) -> None:
        self._insert_unit(client, domains=["envelope-shape"])
        resp = client.get("/api/v1/knowledge", params={"domains": ["envelope-shape"]})
        assert resp.status_code == 200
        body = resp.json()
        assert set(body.keys()) == {"data"}
        assert isinstance(body["data"], list)

    def test_query_boosts_matching_language(self, client: TestClient) -> None:
        self._insert_unit(
            client,
            domains=["web"],
            context={"languages": ["python"], "frameworks": []},
        )
        self._insert_unit(
            client,
            domains=["web"],
            context={"languages": ["go"], "frameworks": []},
        )
        resp = client.get("/api/v1/knowledge", params={"domains": ["web"], "languages": ["python"]})
        assert resp.status_code == 200
        results = resp.json()["data"]
        assert len(results) == 2
        assert "python" in results[0]["context"]["languages"]

    def test_query_boosts_any_matching_language(self, client: TestClient) -> None:
        self._insert_unit(
            client,
            domains=["web"],
            context={"languages": ["python"], "frameworks": []},
        )
        self._insert_unit(
            client,
            domains=["web"],
            context={"languages": ["go"], "frameworks": []},
        )
        self._insert_unit(
            client,
            domains=["web"],
            context={"languages": ["rust"], "frameworks": []},
        )
        resp = client.get(
            "/api/v1/knowledge",
            params={"domains": ["web"], "languages": ["python", "go"]},
        )
        assert resp.status_code == 200
        results = resp.json()["data"]
        assert len(results) == 3
        top_langs = {results[0]["context"]["languages"][0], results[1]["context"]["languages"][0]}
        assert top_langs == {"python", "go"}

    def test_query_respects_limit(self, client: TestClient) -> None:
        for _ in range(3):
            self._insert_unit(client, domains=["api"])
        resp = client.get("/api/v1/knowledge", params={"domains": ["api"], "limit": 2})
        assert resp.status_code == 200
        assert len(resp.json()["data"]) == 2

    def test_query_rejects_zero_limit(self, client: TestClient) -> None:
        resp = client.get("/api/v1/knowledge", params={"domains": ["api"], "limit": 0})
        assert resp.status_code == 422

    def test_query_boosts_matching_pattern(self, client: TestClient) -> None:
        self._insert_unit(
            client,
            domains=["api"],
            context={"languages": [], "frameworks": [], "pattern": "api-client"},
        )
        self._insert_unit(
            client,
            domains=["api"],
            context={"languages": [], "frameworks": [], "pattern": "other-pattern"},
        )
        resp = client.get("/api/v1/knowledge", params={"domains": ["api"], "pattern": "api-client"})
        assert resp.status_code == 200
        results = resp.json()["data"]
        assert len(results) == 2
        assert results[0]["context"]["pattern"] == "api-client"

    def test_query_finds_expected_unit_across_distinct_domains(self, client: TestClient) -> None:
        self._insert_unit(
            client,
            domains=["astronomy"],
            insight={
                "summary": "Classify exoplanets by transit depth",
                "detail": "Use transit-light-curve features to identify likely exoplanets.",
                "action": "Prioritize follow-up spectroscopy for high-confidence candidates.",
            },
        )
        self._insert_unit(
            client,
            domains=["culinary"],
            insight={
                "summary": "Balance acidity in tomato sauces",
                "detail": "A small amount of fat and slow simmering rounds harsh acidity.",
                "action": "Adjust with olive oil and reduce over low heat.",
            },
        )
        self._insert_unit(
            client,
            domains=["cybersecurity"],
            insight={
                "summary": "Rotate API keys on a fixed cadence",
                "detail": "Short-lived credentials reduce blast radius after compromise.",
                "action": "Automate key rollover every 30 days.",
            },
        )

        resp = client.get("/api/v1/knowledge", params={"domains": ["astronomy"]})
        assert resp.status_code == 200
        results = resp.json()
        assert len(results["data"]) == 1
        result = results["data"][0]
        assert result["domains"] == ["astronomy"]
        assert "exoplanets" in result["insight"]["summary"].lower()

    def test_query_returns_best_result_with_domain_overlap(self, client: TestClient) -> None:
        if not semsearch.is_enabled():
            pytest.skip("semantic dependencies are not enabled")
        try:
            asyncio.run(semsearch.queries._get_embeddings(["connectivity check"]))
        except (ConnectionError, TimeoutError, RuntimeError) as exc:
            pytest.skip(f"embedding server unavailable: {exc}")

        ku1 = self._insert_unit(
            client,
            domains=["astronomy"],
            insight={
                "summary": "Detect exoplanets from transit dips",
                "detail": "Transit photometry captures periodic brightness dips from orbiting planets.",
                "action": "Prioritize stars with consistent dip timing for follow-up observations.",
            },
        )
        ku2 = self._insert_unit(
            client,
            domains=["astronomy"],
            insight={
                "summary": "Map chemical enrichment in HII regions",
                "detail": "Emission line analysis identifies the abundance of heavy elements (metals) like oxygen"
                " and nitrogen within ionized gas clouds.",
                "action": "Target low-metallicity regions to study star formation conditions similar"
                " to the early universe.",
            },
        )
        self._insert_unit(
            client,
            domains=["cybersecurity"],
            insight={
                "summary": "Rotate credentials after incident response",
                "detail": "Credential rotation limits persistence after compromise.",
                "action": "Automate revocation and key replacement workflows.",
            },
        )

        resp = client.get("/api/v1/knowledge", params={"domains": ["astronomy"]})
        assert resp.status_code == 200
        results = resp.json()
        result_confidences = {result["id"]: result["evidence"]["confidence"] for result in results["data"]}
        assert len(results["data"]) >= 1
        result = results["data"][0]
        assert ku1["id"] in result_confidences and ku2["id"] in result_confidences
        assert result["domains"] == ["astronomy"]
        assert result_confidences[ku1["id"]] >= result_confidences[ku2["id"]]


class TestConfirm:
    def test_confirm_boosts_confidence(self, client: TestClient) -> None:
        created = client.post("/api/v1/knowledge", json=_propose_payload()).json()
        _approve_unit(client, created["id"])
        resp = client.post(f"/api/v1/knowledge/{created['id']}/confirmations")
        assert resp.status_code == 201
        body = resp.json()
        assert "created_by" not in body
        assert body["evidence"]["confirmations"] == 2
        assert body["evidence"]["confidence"] > 0.5

    def test_confirm_pending_unit_returns_404(self, client: TestClient) -> None:
        created = client.post("/api/v1/knowledge", json=_propose_payload()).json()
        resp = client.post(f"/api/v1/knowledge/{created['id']}/confirmations")
        assert resp.status_code == 404

    def test_confirm_missing_unit_returns_404(self, client: TestClient) -> None:
        resp = client.post("/api/v1/knowledge/ku_nonexistent/confirmations")
        assert resp.status_code == 404
        assert "not found" in resp.json()["detail"].lower()


class TestFlag:
    def test_flag_reduces_confidence(self, client: TestClient) -> None:
        created = client.post("/api/v1/knowledge", json=_propose_payload()).json()
        _approve_unit(client, created["id"])
        resp = client.post(f"/api/v1/knowledge/{created['id']}/flags", json={"reason": "stale"})
        assert resp.status_code == 201
        body = resp.json()
        assert "created_by" not in body
        assert body["evidence"]["confidence"] < 0.5
        assert len(body["flags"]) == 1

    def test_flag_pending_unit_returns_404(self, client: TestClient) -> None:
        created = client.post("/api/v1/knowledge", json=_propose_payload()).json()
        resp = client.post(f"/api/v1/knowledge/{created['id']}/flags", json={"reason": "stale"})
        assert resp.status_code == 404

    def test_flag_missing_unit_returns_404(self, client: TestClient) -> None:
        resp = client.post("/api/v1/knowledge/ku_nonexistent/flags", json={"reason": "stale"})
        assert resp.status_code == 404

    def test_flag_with_invalid_reason_rejected(self, client: TestClient) -> None:
        created = client.post("/api/v1/knowledge", json=_propose_payload()).json()
        resp = client.post(f"/api/v1/knowledge/{created['id']}/flags", json={"reason": "invalid_reason"})
        assert resp.status_code == 422

    def test_flag_duplicate_records_duplicate_of(self, client: TestClient) -> None:
        created = client.post("/api/v1/knowledge", json=_propose_payload()).json()
        _approve_unit(client, created["id"])
        resp = client.post(
            f"/api/v1/knowledge/{created['id']}/flags",
            json={"reason": "duplicate", "duplicate_of": "ku_00000000000000000000000000000001"},
        )
        assert resp.status_code == 201
        flags = resp.json()["flags"]
        assert [(f["reason"], f["duplicate_of"]) for f in flags] == [
            ("duplicate", "ku_00000000000000000000000000000001")
        ]

    def test_flag_duplicate_without_duplicate_of_rejected(self, client: TestClient) -> None:
        created = client.post("/api/v1/knowledge", json=_propose_payload()).json()
        _approve_unit(client, created["id"])
        resp = client.post(f"/api/v1/knowledge/{created['id']}/flags", json={"reason": "duplicate"})
        assert resp.status_code == 422

    def test_flag_duplicate_with_malformed_duplicate_of_rejected(self, client: TestClient) -> None:
        created = client.post("/api/v1/knowledge", json=_propose_payload()).json()
        _approve_unit(client, created["id"])
        resp = client.post(
            f"/api/v1/knowledge/{created['id']}/flags",
            json={"reason": "duplicate", "duplicate_of": "ku_original"},
        )
        assert resp.status_code == 422


class TestStats:
    def test_stats_empty_store(self, client: TestClient) -> None:
        resp = client.get("/api/v1/knowledge/stats")
        assert resp.status_code == 200
        body = resp.json()
        assert body["total_count"] == 0
        assert body["tier_counts"] == {}
        assert body["domain_counts"] == {}
        assert body["confidence_distribution"] == {
            "0.0-0.3": 0,
            "0.3-0.5": 0,
            "0.5-0.7": 0,
            "0.7-1.0": 0,
        }

    def test_stats_after_inserts(self, client: TestClient) -> None:
        r1 = client.post("/api/v1/knowledge", json=_propose_payload(domains=["api", "auth"]))
        r2 = client.post("/api/v1/knowledge", json=_propose_payload(domains=["api", "payments"]))
        reviews = ReviewRepository(client.app.state.database)
        asyncio.run(reviews.set_status(r1.json()["id"], "approved", "tester"))
        asyncio.run(reviews.set_status(r2.json()["id"], "approved", "tester"))
        resp = client.get("/api/v1/knowledge/stats")
        assert resp.status_code == 200
        body = resp.json()
        assert body["total_count"] == 2
        assert body["tier_counts"] == {"private": 2}
        assert body["domain_counts"]["api"] == 2
        assert body["domain_counts"]["auth"] == 1
        assert body["domain_counts"]["payments"] == 1
        # Freshly approved units sit at the default 0.5 confidence.
        assert body["confidence_distribution"]["0.5-0.7"] == 2

    def test_stats_body_decodes_as_store_stats(self, client: TestClient) -> None:
        """The stats body validates against the SDK's public StoreStats model.

        Pins the wire contract to the canonical StoreStats vocabulary so the
        server response and the SDK decoders cannot drift apart.
        """
        created = client.post("/api/v1/knowledge", json=_propose_payload(domains=["api"]))
        _approve_unit(client, created.json()["id"])
        resp = client.get("/api/v1/knowledge/stats")
        stats = StoreStats.model_validate(resp.json())
        assert stats.total_count == 1
        assert stats.tier_counts == {"private": 1}
        assert stats.domain_counts == {"api": 1}
        assert stats.confidence_distribution["0.5-0.7"] == 1


class TestReviewLifecycleEndToEnd:
    """End-to-end test covering propose -> review -> query -> stats lifecycle."""

    def test_full_review_lifecycle(self, client: TestClient) -> None:
        from cq_server.auth import hash_password
        from cq_server.repositories import UserRepository

        users = UserRepository(client.app.state.database)
        asyncio.run(users.create("reviewer", hash_password("pass123")))

        # Log in.
        login_resp = client.post(
            "/api/v1/auth/login",
            json={
                "username": "reviewer",
                "password": "pass123",  # pragma: allowlist secret
            },
        )
        assert login_resp.status_code == 200
        token = login_resp.json()["token"]
        headers = {"Authorization": f"Bearer {token}"}

        # Agent proposes a KU.
        propose_resp = client.post("/api/v1/knowledge", json=_propose_payload(domains=["e2e-test"]))
        assert propose_resp.status_code == 201
        unit_id = propose_resp.json()["id"]

        # KU is not queryable yet (pending).
        query_resp = client.get("/api/v1/knowledge", params={"domains": ["e2e-test"]})
        assert len(query_resp.json()["data"]) == 0

        # KU appears in review queue.
        queue_resp = client.get("/api/v1/review/queue", headers=headers)
        assert queue_resp.json()["total"] == 1

        # Reviewer approves the KU.
        approve_resp = client.post(f"/api/v1/review/{unit_id}/approve", headers=headers)
        assert approve_resp.status_code == 200
        assert approve_resp.json()["status"] == "approved"

        # KU is now queryable.
        query_resp = client.get("/api/v1/knowledge", params={"domains": ["e2e-test"]})
        assert len(query_resp.json()["data"]) == 1

        # Queue is empty.
        queue_resp = client.get("/api/v1/review/queue", headers=headers)
        assert queue_resp.json()["total"] == 0

        # Agent can confirm the approved KU.
        confirm_resp = client.post(f"/api/v1/knowledge/{unit_id}/confirmations")
        assert confirm_resp.status_code == 201
        assert confirm_resp.json()["evidence"]["confirmations"] == 2

        # Stats reflect the state including trends.
        stats_resp = client.get("/api/v1/review/stats", headers=headers)
        body = stats_resp.json()
        assert body["counts"]["approved"] == 1
        assert "trends" in body
        assert "daily" in body["trends"]


class TestEndToEnd:
    def test_propose_confirm_flag_lifecycle(self, client: TestClient) -> None:
        # Propose a unit.
        payload = _propose_payload(
            domains=["api", "payments"],
            context={"languages": ["python"], "frameworks": ["fastapi"]},
        )
        created = client.post("/api/v1/knowledge", json=payload)
        assert created.status_code == 201
        unit_id = created.json()["id"]

        # Approve the unit so it becomes queryable.
        _approve_unit(client, unit_id)

        # Query returns the unit.
        resp = client.get(
            "/api/v1/knowledge",
            params={"domains": ["api", "payments"], "languages": ["python"]},
        )
        assert len(resp.json()["data"]) == 1
        assert resp.json()["data"][0]["evidence"]["confidence"] == 0.5

        # Confirm boosts confidence.
        resp = client.post(f"/api/v1/knowledge/{unit_id}/confirmations")
        assert resp.status_code == 201

        resp = client.get("/api/v1/knowledge", params={"domains": ["api", "payments"]})
        assert resp.json()["data"][0]["evidence"]["confidence"] == pytest.approx(0.6)

        # Flag reduces confidence.
        resp = client.post(f"/api/v1/knowledge/{unit_id}/flags", json={"reason": "stale"})
        assert resp.status_code == 201

        resp = client.get("/api/v1/knowledge", params={"domains": ["api", "payments"]})
        result = resp.json()["data"][0]
        assert result["evidence"]["confidence"] == pytest.approx(0.45)
        assert len(result["flags"]) == 1

        # Stats reflect the unit.
        resp = client.get("/api/v1/knowledge/stats")
        assert resp.json()["total_count"] == 1


class TestDatabaseUrlBoot:
    """Smoke-tests for #309 — server boots under each env-var combo.

    Three boots, one per branch of ``resolve_database_url`` precedence.
    The contract is that ``CQ_DATABASE_URL`` wins over ``CQ_DB_PATH``
    when both are set, and that either one in isolation also brings up
    a working server.
    """

    def _boot_and_health(self, monkeypatch: pytest.MonkeyPatch) -> None:
        monkeypatch.setenv("CQ_JWT_SECRET", "test-secret-please-ignore-len")
        monkeypatch.setenv("CQ_API_KEY_PEPPER", "test-pepper")
        with TestClient(app) as c:
            assert c.get("/api/v1/health").status_code == 200

    def test_boots_with_only_cq_db_path(self, tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
        monkeypatch.delenv("CQ_DATABASE_URL", raising=False)
        monkeypatch.setenv("CQ_DB_PATH", str(tmp_path / "legacy.db"))
        self._boot_and_health(monkeypatch)
        assert (tmp_path / "legacy.db").exists()

    def test_boots_with_cq_database_url(self, tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
        monkeypatch.delenv("CQ_DB_PATH", raising=False)
        winning = tmp_path / "from_url.db"
        monkeypatch.setenv("CQ_DATABASE_URL", f"sqlite:///{winning}")
        self._boot_and_health(monkeypatch)
        assert winning.exists()

    def test_cq_database_url_wins_over_cq_db_path(self, tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
        winning = tmp_path / "winning.db"
        losing = tmp_path / "losing.db"
        monkeypatch.setenv("CQ_DATABASE_URL", f"sqlite:///{winning}")
        monkeypatch.setenv("CQ_DB_PATH", str(losing))
        self._boot_and_health(monkeypatch)
        assert winning.exists()
        assert not losing.exists()


class TestApiKeyEnforcement:
    def test_propose_without_key_is_rejected(self, enforced_client: TestClient) -> None:
        resp = enforced_client.post("/api/v1/knowledge", json=_propose_payload())
        assert resp.status_code == 401

    def test_propose_with_wrong_prefix_is_rejected(self, enforced_client: TestClient) -> None:
        resp = enforced_client.post(
            "/api/v1/knowledge",
            json=_propose_payload(),
            headers={"Authorization": "Bearer sk-something"},
        )
        assert resp.status_code == 401

    def test_propose_with_unknown_key_is_rejected(self, enforced_client: TestClient) -> None:
        resp = enforced_client.post(
            "/api/v1/knowledge",
            json=_propose_payload(),
            headers={"Authorization": "Bearer cqa_unknownkey"},
        )
        assert resp.status_code == 401

    def test_propose_with_valid_key_succeeds(self, enforced_client: TestClient) -> None:
        jwt_token = _seed_user_and_login(enforced_client)
        api_token = _create_api_key_plaintext(enforced_client, jwt_token)
        resp = enforced_client.post(
            "/api/v1/knowledge",
            json=_propose_payload(),
            headers={"Authorization": f"Bearer {api_token}"},
        )
        assert resp.status_code == 201

    def test_propose_overrides_created_by(self, enforced_client: TestClient) -> None:
        jwt_token = _seed_user_and_login(enforced_client, username="alice")
        api_token = _create_api_key_plaintext(enforced_client, jwt_token)
        payload = _propose_payload()
        payload["created_by"] = "impostor"
        resp = enforced_client.post(
            "/api/v1/knowledge",
            json=payload,
            headers={"Authorization": f"Bearer {api_token}"},
        )
        assert resp.status_code == 201
        assert resp.json()["created_by"] == "alice"

    def test_propose_with_revoked_key_is_rejected(self, enforced_client: TestClient) -> None:
        jwt_token = _seed_user_and_login(enforced_client)
        create_resp = enforced_client.post(
            "/api/v1/users/me/api-keys",
            headers={"Authorization": f"Bearer {jwt_token}"},
            json={"name": "revokeable", "ttl": "30d"},
        )
        body = create_resp.json()
        api_token = body["token"]
        enforced_client.post(
            f"/api/v1/users/me/api-keys/{body['id']}/revoke",
            headers={"Authorization": f"Bearer {jwt_token}"},
        )
        resp = enforced_client.post(
            "/api/v1/knowledge",
            json=_propose_payload(),
            headers={"Authorization": f"Bearer {api_token}"},
        )
        assert resp.status_code == 401

    def test_query_stays_open_under_enforcement(self, enforced_client: TestClient) -> None:
        resp = enforced_client.get("/api/v1/knowledge", params={"domains": ["anything"]})
        assert resp.status_code == 200

    def test_query_omits_created_by_from_response(self, enforced_client: TestClient) -> None:
        jwt_token = _seed_user_and_login(enforced_client, username="alice")
        api_token = _create_api_key_plaintext(enforced_client, jwt_token)
        propose = enforced_client.post(
            "/api/v1/knowledge",
            json=_propose_payload(domains=["privacy"]),
            headers={"Authorization": f"Bearer {api_token}"},
        )
        assert propose.status_code == 201
        _approve_unit(enforced_client, propose.json()["id"])

        query = enforced_client.get("/api/v1/knowledge", params={"domains": ["privacy"]})
        assert query.status_code == 200
        results = query.json()["data"]
        assert len(results) == 1
        assert "created_by" not in results[0]

    def test_stats_stays_open_under_enforcement(self, enforced_client: TestClient) -> None:
        resp = enforced_client.get("/api/v1/knowledge/stats")
        assert resp.status_code == 200

    def test_health_stays_open_under_enforcement(self, enforced_client: TestClient) -> None:
        resp = enforced_client.get("/api/v1/health")
        assert resp.status_code == 200

    def test_last_used_at_updates_after_request(self, enforced_client: TestClient) -> None:
        jwt_token = _seed_user_and_login(enforced_client)
        create = enforced_client.post(
            "/api/v1/users/me/api-keys",
            headers={"Authorization": f"Bearer {jwt_token}"},
            json={"name": "trace", "ttl": "30d"},
        ).json()
        api_token = create["token"]
        listed = enforced_client.get(
            "/api/v1/users/me/api-keys",
            headers={"Authorization": f"Bearer {jwt_token}"},
        ).json()
        assert listed["data"][0]["last_used_at"] is None

        enforced_client.post(
            "/api/v1/knowledge",
            json=_propose_payload(),
            headers={"Authorization": f"Bearer {api_token}"},
        )

        listed_after = enforced_client.get(
            "/api/v1/users/me/api-keys",
            headers={"Authorization": f"Bearer {jwt_token}"},
        ).json()
        assert listed_after["data"][0]["last_used_at"] is not None

    def test_confirm_and_flag_require_api_key(self, enforced_client: TestClient) -> None:
        jwt_token = _seed_user_and_login(enforced_client)
        api_token = _create_api_key_plaintext(enforced_client, jwt_token)
        propose_resp = enforced_client.post(
            "/api/v1/knowledge",
            json=_propose_payload(),
            headers={"Authorization": f"Bearer {api_token}"},
        )
        unit_id = propose_resp.json()["id"]
        _approve_unit(enforced_client, unit_id)

        # Without key both are rejected.
        assert enforced_client.post(f"/api/v1/knowledge/{unit_id}/confirmations").status_code == 401
        assert enforced_client.post(f"/api/v1/knowledge/{unit_id}/flags", json={"reason": "stale"}).status_code == 401

        # With key both succeed.
        headers = {"Authorization": f"Bearer {api_token}"}
        assert enforced_client.post(f"/api/v1/knowledge/{unit_id}/confirmations", headers=headers).status_code == 201
        assert (
            enforced_client.post(
                f"/api/v1/knowledge/{unit_id}/flags", json={"reason": "stale"}, headers=headers
            ).status_code
            == 201
        )
