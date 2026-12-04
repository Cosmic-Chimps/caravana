-- Feature 068: deploy tokens for a whole project.
--
-- scope_environment narrows a deploy token to one environment of its project.
-- NULL means every environment (previews included), which is what every token
-- made before this migration means, so no stored token changes. scope_app is
-- optional for a deploy token from now on: a token with a project and no app
-- may deploy every app of the project.
ALTER TABLE api_tokens ADD COLUMN scope_environment TEXT;
