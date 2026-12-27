"""Tests for confidence scoring and relevance functions."""

import pytest

from cq.models import Context, FlagReason, Insight, create_knowledge_unit
from cq.scoring import apply_confirmation, apply_flag, calculate_relevance


def _make_unit(**overrides):
    defaults = {
        "domains": ["databases", "performance"],
        "insight": Insight(
            summary="Use connection pooling",
            detail="Database connections are expensive to create.",
            action="Configure a connection pool with a max size of 10.",
        ),
    }
    defaults.update(overrides)
    return create_knowledge_unit(**defaults)


class TestApplyConfirmation:
    def test_increases_confidence_by_point_one(self):
        unit = _make_unit()
        confirmed = apply_confirmation(unit)
        assert confirmed.evidence.confidence == pytest.approx(0.6)

    def test_caps_confidence_at_one(self):
        unit = _make_unit()
        for _ in range(10):
            unit = apply_confirmation(unit)
        assert unit.evidence.confidence == 1.0

    def test_increments_confirmations_count(self):
        unit = _make_unit()
        assert unit.evidence.confirmations == 1
        confirmed = apply_confirmation(unit)
        assert confirmed.evidence.confirmations == 2

    def test_updates_last_confirmed_timestamp(self):
        unit = _make_unit()
        original_timestamp = unit.evidence.last_confirmed
        confirmed = apply_confirmation(unit)
        assert confirmed.evidence.last_confirmed >= original_timestamp

    def test_does_not_mutate_original(self):
        unit = _make_unit()
        original_confidence = unit.evidence.confidence
        apply_confirmation(unit)
        assert unit.evidence.confidence == original_confidence


class TestApplyFlag:
    def test_decreases_confidence_by_point_one_five(self):
        unit = _make_unit()
        flagged = apply_flag(unit, FlagReason.STALE)
        assert flagged.evidence.confidence == pytest.approx(0.35)

    def test_floors_confidence_at_zero(self):
        unit = _make_unit()
        for _ in range(10):
            unit = apply_flag(unit, FlagReason.INCORRECT)
        assert unit.evidence.confidence == 0.0

    def test_does_not_mutate_original(self):
        unit = _make_unit()
        original_confidence = unit.evidence.confidence
        apply_flag(unit, FlagReason.DUPLICATE, duplicate_of="ku_00000000000000000000000000000001")
        assert unit.evidence.confidence == original_confidence

    def test_records_single_flag(self):
        unit = _make_unit()
        flagged = apply_flag(unit, FlagReason.STALE)
        assert len(flagged.flags) == 1
        assert flagged.flags[0].reason == FlagReason.STALE

    def test_records_multiple_flags(self):
        unit = _make_unit()
        unit = apply_flag(unit, FlagReason.STALE)
        unit = apply_flag(unit, FlagReason.INCORRECT)
        assert len(unit.flags) == 2
        assert unit.flags[0].reason == FlagReason.STALE
        assert unit.flags[1].reason == FlagReason.INCORRECT

    def test_records_detail(self):
        unit = _make_unit()
        flagged = apply_flag(unit, FlagReason.STALE, detail="Fixed in 2.0.")
        assert flagged.flags[0].detail == "Fixed in 2.0."

    def test_detail_defaults_to_none(self):
        unit = _make_unit()
        flagged = apply_flag(unit, FlagReason.STALE)
        assert flagged.flags[0].detail is None

    def test_flag_has_timestamp(self):
        unit = _make_unit()
        flagged = apply_flag(unit, FlagReason.DUPLICATE, duplicate_of="ku_00000000000000000000000000000001")
        assert flagged.flags[0].timestamp is not None

    def test_original_unit_has_no_flags(self):
        unit = _make_unit()
        apply_flag(unit, FlagReason.STALE)
        assert len(unit.flags) == 0


class TestCalculateRelevance:
    def test_exact_domain_match_scores_higher_than_partial(self):
        unit = _make_unit(domains=["databases", "performance"])
        exact_score = calculate_relevance(unit, ["databases", "performance"])
        partial_score = calculate_relevance(unit, ["databases"])
        assert exact_score > partial_score

    def test_no_domain_overlap_gives_zero(self):
        unit = _make_unit(domains=["databases"])
        score = calculate_relevance(unit, ["networking"])
        assert score == 0.0

    def test_language_match_adds_secondary_signal(self):
        unit = _make_unit(context=Context(languages=["python"], frameworks=[]))
        score_with_lang = calculate_relevance(unit, ["databases"], query_languages=["python"])
        score_without_lang = calculate_relevance(unit, ["databases"], query_languages=None)
        assert score_with_lang > score_without_lang

    def test_framework_match_adds_secondary_signal(self):
        unit = _make_unit(context=Context(languages=[], frameworks=["django"]))
        score_with_fw = calculate_relevance(unit, ["databases"], query_frameworks=["django"])
        score_without_fw = calculate_relevance(unit, ["databases"], query_frameworks=None)
        assert score_with_fw > score_without_fw

    def test_full_match_on_domain_language_framework(self):
        unit = _make_unit(
            domains=["databases"],
            context=Context(languages=["python"], frameworks=["django"]),
        )
        score = calculate_relevance(
            unit,
            ["databases"],
            query_languages=["python"],
            query_frameworks=["django"],
        )
        assert score == pytest.approx(0.85)

    def test_multi_language_query_boosts_on_any_overlap(self):
        unit = _make_unit(context=Context(languages=["python"], frameworks=[]))
        score_overlap = calculate_relevance(unit, ["databases"], query_languages=["go", "python"])
        score_no_overlap = calculate_relevance(unit, ["databases"], query_languages=["go", "rust"])
        score_none = calculate_relevance(unit, ["databases"], query_languages=None)
        assert score_overlap > score_none
        assert score_no_overlap == score_none

    def test_multi_framework_query_boosts_on_any_overlap(self):
        unit = _make_unit(context=Context(languages=[], frameworks=["django"]))
        score_overlap = calculate_relevance(unit, ["databases"], query_frameworks=["flask", "django"])
        score_no_overlap = calculate_relevance(unit, ["databases"], query_frameworks=["flask", "fastapi"])
        score_none = calculate_relevance(unit, ["databases"], query_frameworks=None)
        assert score_overlap > score_none
        assert score_no_overlap == score_none

    def test_language_match_is_case_insensitive(self):
        """A unit storing a mixed-case language matches a lowercase query.

        Query paths lowercase the query, so a stored "Python" is otherwise unreachable.
        """
        unit = _make_unit(context=Context(languages=["Python"], frameworks=[]))
        matched = calculate_relevance(unit, ["databases"], query_languages=["python"])
        baseline = calculate_relevance(unit, ["databases"], query_languages=None)
        assert matched > baseline

    def test_framework_match_is_case_insensitive(self):
        """A unit storing a mixed-case framework matches a lowercase query."""
        unit = _make_unit(context=Context(languages=[], frameworks=["Django"]))
        matched = calculate_relevance(unit, ["databases"], query_frameworks=["django"])
        baseline = calculate_relevance(unit, ["databases"], query_frameworks=None)
        assert matched > baseline

    def test_relevance_is_between_zero_and_one(self):
        unit = _make_unit(
            domains=["databases", "performance"],
            context=Context(languages=["python"], frameworks=["django"]),
        )
        score = calculate_relevance(
            unit,
            ["databases", "caching"],
            query_languages=["python"],
            query_frameworks=["flask"],
        )
        assert 0.0 <= score <= 1.0

    def test_relevance_clamped_to_ceiling(self):
        unit = _make_unit(
            domains=["databases"],
            context=Context(languages=["python"], frameworks=["django"]),
        )
        with pytest.MonkeyPatch.context() as mp:
            mp.setattr("cq.scoring._DOMAIN_WEIGHT", 0.8)
            mp.setattr("cq.scoring._LANGUAGE_WEIGHT", 0.8)
            mp.setattr("cq.scoring._FRAMEWORK_WEIGHT", 0.8)
            score = calculate_relevance(
                unit,
                ["databases"],
                query_languages=["python"],
                query_frameworks=["django"],
            )
        assert score == 1.0

    def test_relevance_clamped_to_floor(self):
        unit = _make_unit(domains=["databases"])
        with pytest.MonkeyPatch.context() as mp:
            mp.setattr("cq.scoring._DOMAIN_WEIGHT", -1.0)
            score = calculate_relevance(unit, ["databases"])
        assert score == 0.0

    def test_bare_string_query_domains_coerced_to_list(self):
        unit = _make_unit(domains=["databases"])
        score = calculate_relevance(unit, "databases")  # type: ignore[arg-type]
        expected = calculate_relevance(unit, ["databases"])
        assert score == expected

    def test_bare_string_query_languages_coerced_to_list(self):
        unit = _make_unit(context=Context(languages=["python"]))
        score = calculate_relevance(
            unit,
            ["databases"],
            query_languages="python",  # type: ignore[arg-type]
        )
        expected = calculate_relevance(unit, ["databases"], query_languages=["python"])
        assert score == expected

    def test_bare_string_query_frameworks_coerced_to_list(self):
        unit = _make_unit(context=Context(frameworks=["django"]))
        score = calculate_relevance(
            unit,
            ["databases"],
            query_frameworks="django",  # type: ignore[arg-type]
        )
        expected = calculate_relevance(unit, ["databases"], query_frameworks=["django"])
        assert score == expected


class TestPatternBoost:
    def test_matching_pattern_boosts_score(self):
        unit = _make_unit(
            domains=["api"],
            context=Context(pattern="api-client"),
        )
        with_p = calculate_relevance(unit, ["api"], query_pattern="api-client")
        without = calculate_relevance(unit, ["api"])
        assert with_p > without
        assert abs((without + 0.15) - with_p) < 1e-9

    def test_non_matching_pattern_adds_nothing(self):
        unit = _make_unit(
            domains=["api"],
            context=Context(pattern="api-client"),
        )
        with_p = calculate_relevance(unit, ["api"], query_pattern="cli-tool")
        without = calculate_relevance(unit, ["api"])
        assert with_p == without

    def test_pattern_match_is_case_insensitive(self):
        unit = _make_unit(
            domains=["api"],
            context=Context(pattern="api-client"),
        )
        upper = calculate_relevance(unit, ["api"], query_pattern="API-Client")
        lower = calculate_relevance(unit, ["api"], query_pattern="api-client")
        assert upper == lower

    def test_empty_stored_pattern_never_matches(self):
        unit = _make_unit(domains=["api"])
        score = calculate_relevance(unit, ["api"], query_pattern="any")
        baseline = calculate_relevance(unit, ["api"])
        assert score == baseline

    def test_all_signals_match_reaches_one(self):
        unit = _make_unit(
            domains=["api"],
            context=Context(languages=["python"], frameworks=["fastapi"], pattern="api-client"),
        )
        score = calculate_relevance(
            unit,
            ["api"],
            query_languages=["python"],
            query_frameworks=["fastapi"],
            query_pattern="api-client",
        )
        assert abs(score - 1.0) < 1e-9
