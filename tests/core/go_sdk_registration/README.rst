go_sdk registration
===================

go_sdk_registration_test
------------------------
Verifies that the ``go_sdk`` extension doesn't register the SDKs of modules
other than the root module and rules_go but still creates their repositories,
that ``go_sdk.legacy_register_non_root_sdks()`` registers them again, and that
rules_go's default SDKs are only registered for exec platforms the root
module's SDKs don't cover.
