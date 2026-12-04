data "octopusdeploy_lifecycles" "lifecycle_default_lifecycle" {
  ids          = null
  partial_name = "Default Lifecycle"
  skip         = 0
  take         = 1
}

data "octopusdeploy_project_groups" "default_project_group" {
  ids          = null
  partial_name = "Default Project Group"
  skip         = 0
  take         = 1
}

data "octopusdeploy_worker_pools" "workerpool_default" {
  name = "Default Worker Pool"
  ids  = null
  skip = 0
  take = 1
}

data "octopusdeploy_feeds" "built_in_feed" {
  feed_type    = "BuiltIn"
  ids          = null
  partial_name = ""
  skip         = 0
  take         = 1
}


resource "octopusdeploy_project" "deploy_frontend_project" {
  default_guided_failure_mode          = "EnvironmentDefault"
  default_to_skip_if_already_installed = false
  description                          = "Test project"
  is_disabled                          = false
  is_discrete_channel_release          = false
  is_version_controlled                = false
  lifecycle_id                         = data.octopusdeploy_lifecycles.lifecycle_default_lifecycle.lifecycles[0].id
  name                                 = "Test"
  project_group_id                     = data.octopusdeploy_project_groups.default_project_group.project_groups[0].id
  tenanted_deployment_participation    = "Untenanted"
  space_id                             = var.octopus_space_id
  included_library_variable_sets       = []

  connectivity_policy {
    allow_deployments_to_no_targets = false
    exclude_unhealthy_targets       = false
    skip_machine_behavior           = "SkipUnavailableMachines"
  }
}

resource "octopusdeploy_variable" "variablea" {
  owner_id     = octopusdeploy_project.deploy_frontend_project.id
  value        = "WhateverA"
  name         = "VariableA"
  type         = "String"
  description  = ""
  is_sensitive = false
  depends_on   = []
}

resource "octopusdeploy_variable" "variableb" {
  owner_id     = octopusdeploy_project.deploy_frontend_project.id
  value        = "WhateverB"
  name         = "VariableB"
  type         = "String"
  description  = ""
  is_sensitive = false
  depends_on   = []
}

resource "octopusdeploy_process" "deployment_process_project_api_gateway" {
  project_id = octopusdeploy_project.deploy_frontend_project.id
}

resource "octopusdeploy_process_step" "deployment_process_project_api_gateway_deploy_node_js_app" {
  process_id          = octopusdeploy_process.deployment_process_project_api_gateway.id
  name                = "Deploy Node.js app"
  type                = "Octopus.Script"
  condition           = "Success"
  package_requirement = "LetOctopusDecide"
  start_trigger       = "StartAfterPrevious"
  is_disabled         = false
  is_required         = false
  worker_pool_id      = data.octopusdeploy_worker_pools.workerpool_default.worker_pools[0].id
  packages = {
    "RandomQuotes-JS" = {
      package_id           = "RandomQuotes-JS"
      acquisition_location = "Server"
      feed_id              = "${data.octopusdeploy_feeds.built_in_feed.feeds[0].id}"
      properties           = { Extract = "True", SelectionMode = "immediate" }
    }
  }
  execution_properties = {
    "Octopus.Action.RunOnServer"         = "true"
    "Octopus.Action.Script.ScriptSource" = "Inline"
    "Octopus.Action.Script.Syntax"       = "Bash"
    "Octopus.Action.Script.ScriptBody"   = "echo \"#{VariableA} #{VariableB}\""
  }
}

resource "octopusdeploy_process_steps_order" "deployment_process_project_api_gateway" {
  process_id = octopusdeploy_process.deployment_process_project_api_gateway.id
  steps = [
    octopusdeploy_process_step.deployment_process_project_api_gateway_deploy_node_js_app.id
  ]
}

resource "octopusdeploy_project" "deploy_project_two" {
  default_guided_failure_mode          = "EnvironmentDefault"
  default_to_skip_if_already_installed = false
  description                          = "Test project 2"
  is_disabled                          = false
  is_discrete_channel_release          = false
  is_version_controlled                = false
  lifecycle_id                         = data.octopusdeploy_lifecycles.lifecycle_default_lifecycle.lifecycles[0].id
  name                                 = "Test 2"
  project_group_id                     = data.octopusdeploy_project_groups.default_project_group.project_groups[0].id
  tenanted_deployment_participation    = "Untenanted"
  space_id                             = var.octopus_space_id
  included_library_variable_sets       = []

  connectivity_policy {
    allow_deployments_to_no_targets = false
    exclude_unhealthy_targets       = false
    skip_machine_behavior           = "SkipUnavailableMachines"
  }
}

resource "octopusdeploy_variable" "variabled" {
  owner_id     = octopusdeploy_project.deploy_project_two.id
  value        = "WhateverB"
  name         = "VariableD"
  type         = "String"
  description  = ""
  is_sensitive = false
  depends_on   = []
}

resource "octopusdeploy_variable" "variablec" {
  owner_id     = octopusdeploy_project.deploy_project_two.id
  value        = "WhateverC"
  name         = "VariableC"
  type         = "String"
  description  = ""
  is_sensitive = false
  depends_on   = []
}

resource "octopusdeploy_process" "deployment_process_project_two" {
  project_id = octopusdeploy_project.deploy_project_two.id
}

resource "octopusdeploy_process_step" "deployment_process_project_two_deploy_node_js_app" {
  process_id          = octopusdeploy_process.deployment_process_project_two.id
  name                = "Deploy Node.js app"
  type                = "Octopus.Script"
  condition           = "Success"
  package_requirement = "LetOctopusDecide"
  start_trigger       = "StartAfterPrevious"
  is_disabled         = false
  is_required         = false
  worker_pool_id      = data.octopusdeploy_worker_pools.workerpool_default.worker_pools[0].id
  packages = {
    "RandomQuotes-JS" = {
      package_id           = "RandomQuotes-JS"
      acquisition_location = "Server"
      feed_id              = "${data.octopusdeploy_feeds.built_in_feed.feeds[0].id}"
      properties           = { Extract = "True", SelectionMode = "immediate" }
    }
  }
  execution_properties = {
    "Octopus.Action.RunOnServer"         = "true"
    "Octopus.Action.Script.ScriptSource" = "Inline"
    "Octopus.Action.Script.Syntax"       = "Bash"
    "Octopus.Action.Script.ScriptBody"   = "echo \"#{VariableC} #{VariableD}\""
  }
}

resource "octopusdeploy_process_steps_order" "deployment_process_project_two" {
  process_id = octopusdeploy_process.deployment_process_project_two.id
  steps = [
    octopusdeploy_process_step.deployment_process_project_two_deploy_node_js_app.id
  ]
}