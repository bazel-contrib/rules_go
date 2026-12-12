go_sdk registration
===================

go_sdk_registration_test
------------------------
Verifies that the ``go_sdk`` extension ignores the SDKs of modules other than
the root module and rules_go, that it doesn't register rules_go's default SDKs
if the root module registers an SDK, and that
``go_sdk.legacy_sdk_registration()`` registers all of them again.

go_sdk_min_version_test
-----------------------
Verifies that, if the root module doesn't register an SDK, rules_go's default
SDKs use the highest Go version requested by other modules, but not one lower
than rules_go's own version, and that only the ``go`` directive of a
dependency's ``from_file`` tag counts.
