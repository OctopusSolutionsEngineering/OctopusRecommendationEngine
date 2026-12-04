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

resource "octopusdeploy_project" "project_with_no_process" {
  default_guided_failure_mode          = "EnvironmentDefault"
  default_to_skip_if_already_installed = false
  description                          = "Test project with no process"
  is_disabled                          = false
  is_discrete_channel_release          = false
  is_version_controlled                = false
  lifecycle_id                         = data.octopusdeploy_lifecycles.lifecycle_default_lifecycle.lifecycles[0].id
  name                                 = "Test no process"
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

resource "octopusdeploy_runbook" "runbook_no_process" {
  project_id         = octopusdeploy_project.project_with_no_process.id
  name               = "Runbook"
  description        = "Test Runbook"
  multi_tenancy_mode = "Untenanted"
  connectivity_policy {
    allow_deployments_to_no_targets = false
    exclude_unhealthy_targets       = false
    skip_machine_behavior           = "SkipUnavailableMachines"
  }
  retention_policy {
    quantity_to_keep = 10
  }
  environment_scope           = "Specified"
  environments                = []
  default_guided_failure_mode = "EnvironmentDefault"
  force_package_download      = true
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

resource "octopusdeploy_variable" "jsonvariable" {
  owner_id     = octopusdeploy_project.deploy_frontend_project.id
  value        = "Whatever"
  name         = "propert1:property2:0"
  type         = "String"
  description  = ""
  is_sensitive = false
  depends_on   = []
}

resource "octopusdeploy_variable" "runbookvar" {
  owner_id     = octopusdeploy_project.deploy_frontend_project.id
  value        = "Whatever"
  name         = "Runbook.Variable"
  type         = "String"
  description  = ""
  is_sensitive = false
  depends_on   = []
}

resource "octopusdeploy_variable" "variablea" {
  owner_id     = octopusdeploy_project.deploy_frontend_project.id
  value        = "Whatever"
  name         = "VariableA"
  type         = "String"
  description  = ""
  is_sensitive = false
  depends_on   = []
}

resource "octopusdeploy_variable" "variableb" {
  owner_id     = octopusdeploy_project.deploy_frontend_project.id
  value        = "Whatever"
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

resource "octopusdeploy_runbook" "runbook" {
  project_id         = octopusdeploy_project.deploy_frontend_project.id
  name               = "Runbook"
  description        = "Test Runbook"
  multi_tenancy_mode = "Untenanted"
  connectivity_policy {
    allow_deployments_to_no_targets = false
    exclude_unhealthy_targets       = false
    skip_machine_behavior           = "SkipUnavailableMachines"
  }
  retention_policy {
    quantity_to_keep = 10
  }
  environment_scope           = "Specified"
  environments                = []
  default_guided_failure_mode = "EnvironmentDefault"
  force_package_download      = true
}

resource "octopusdeploy_process" "runbook" {
  project_id = octopusdeploy_runbook.runbook.project_id
  runbook_id = octopusdeploy_runbook.runbook.id
}

resource "octopusdeploy_process_step" "runbook_hello_world_using_powershell" {
  process_id          = octopusdeploy_process.runbook.id
  name                = "Hello world (using PowerShell)"
  type                = "Octopus.Script"
  condition           = "Success"
  package_requirement = "LetOctopusDecide"
  start_trigger       = "StartAfterPrevious"
  is_disabled         = false
  is_required         = true
  packages = {
    "package1" = {
      package_id           = "package1"
      acquisition_location = "Server"
      feed_id              = data.octopusdeploy_feeds.built_in_feed.feeds[0].id
      properties           = { Extract = "True", Purpose = "", SelectionMode = "immediate" }
    }
  }
  execution_properties = {
    "Octopus.Action.RunOnServer"         = "true"
    "Octopus.Action.Script.ScriptSource" = "Inline"
    "Octopus.Action.Script.ScriptBody"   = "Write-Host 'Hello world, using PowerShell #{Runbook.Variable}'\n\n#TODO: Experiment with steps of your own :)\n\nWrite-Host '[Learn more about the types of steps available in Octopus](https://oc.to/OnboardingAddStepsLearnMore)'"
    "Octopus.Action.Script.Syntax"       = "PowerShell"
  }
}

resource "octopusdeploy_process_step" "runbook_test" {
  process_id          = octopusdeploy_process.runbook.id
  name                = "Test"
  type                = "Octopus.TerraformApply"
  condition           = "Success"
  package_requirement = "LetOctopusDecide"
  start_trigger       = "StartAfterPrevious"
  is_disabled         = false
  is_required         = false
  primary_package = {
    package_id           = "terraform"
    acquisition_location = "Server"
    feed_id              = data.octopusdeploy_feeds.built_in_feed.feeds[0].id
    properties           = { SelectionMode = "immediate" }
  }
  execution_properties = {
    "Octopus.Action.RunOnServer"                            = "true"
    "Octopus.Action.Terraform.PlanJsonOutput"               = "False"
    "Octopus.Action.Terraform.TemplateDirectory"            = "blah"
    "Octopus.Action.Terraform.ManagedAccount"               = "None"
    "Octopus.Action.Terraform.GoogleCloudAccount"           = "False"
    "Octopus.Action.Script.ScriptSource"                    = "Package"
    "Octopus.Action.GoogleCloud.UseVMServiceAccount"        = "True"
    "Octopus.Action.Terraform.AzureAccount"                 = "False"
    "Octopus.Action.Terraform.RunAutomaticFileSubstitution" = "True"
    "Octopus.Action.GoogleCloud.ImpersonateServiceAccount"  = "False"
    "Octopus.Action.Terraform.AllowPluginDownloads"         = "True"
  }
}

resource "octopusdeploy_process_steps_order" "runbook" {
  process_id = octopusdeploy_process.runbook.id
  steps = [
    octopusdeploy_process_step.runbook_hello_world_using_powershell.id,
    octopusdeploy_process_step.runbook_test.id
  ]
}