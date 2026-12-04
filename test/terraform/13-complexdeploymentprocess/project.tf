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

resource "octopusdeploy_process_step" "deployment_process_project_api_gateway_step1" {
  process_id          = octopusdeploy_process.deployment_process_project_api_gateway.id
  name                = "Step1"
  type                = "Octopus.Script"
  condition           = "Success"
  package_requirement = "LetOctopusDecide"
  start_trigger       = "StartAfterPrevious"
  is_disabled         = false
  is_required         = false
  worker_pool_id      = data.octopusdeploy_worker_pools.workerpool_default.worker_pools[0].id
  execution_properties = {
    "Octopus.Action.RunOnServer"         = "true"
    "Octopus.Action.Script.ScriptSource" = "Inline"
    "Octopus.Action.Script.Syntax"       = "Bash"
    "Octopus.Action.Script.ScriptBody"   = "echo \"#{VariableA} #{VariableB}\""
  }
}

resource "octopusdeploy_process_step" "deployment_process_project_api_gateway_step2" {
  process_id          = octopusdeploy_process.deployment_process_project_api_gateway.id
  name                = "Step2"
  type                = "Octopus.Script"
  condition           = "Success"
  package_requirement = "LetOctopusDecide"
  start_trigger       = "StartAfterPrevious"
  is_disabled         = false
  is_required         = false
  worker_pool_id      = data.octopusdeploy_worker_pools.workerpool_default.worker_pools[0].id
  execution_properties = {
    "Octopus.Action.RunOnServer"         = "true"
    "Octopus.Action.Script.ScriptSource" = "Inline"
    "Octopus.Action.Script.Syntax"       = "Bash"
    "Octopus.Action.Script.ScriptBody"   = "echo \"#{VariableA} #{VariableB}\""
  }
}

resource "octopusdeploy_process_step" "deployment_process_project_api_gateway_step3" {
  process_id          = octopusdeploy_process.deployment_process_project_api_gateway.id
  name                = "Step3"
  type                = "Octopus.Script"
  condition           = "Success"
  package_requirement = "LetOctopusDecide"
  start_trigger       = "StartAfterPrevious"
  is_disabled         = false
  is_required         = false
  worker_pool_id      = data.octopusdeploy_worker_pools.workerpool_default.worker_pools[0].id
  execution_properties = {
    "Octopus.Action.RunOnServer"         = "true"
    "Octopus.Action.Script.ScriptSource" = "Inline"
    "Octopus.Action.Script.Syntax"       = "Bash"
    "Octopus.Action.Script.ScriptBody"   = "echo \"#{VariableA} #{VariableB}\""
  }
}

resource "octopusdeploy_process_step" "deployment_process_project_api_gateway_step4" {
  process_id          = octopusdeploy_process.deployment_process_project_api_gateway.id
  name                = "Step4"
  type                = "Octopus.Script"
  condition           = "Success"
  package_requirement = "LetOctopusDecide"
  start_trigger       = "StartAfterPrevious"
  is_disabled         = false
  is_required         = false
  worker_pool_id      = data.octopusdeploy_worker_pools.workerpool_default.worker_pools[0].id
  execution_properties = {
    "Octopus.Action.RunOnServer"         = "true"
    "Octopus.Action.Script.ScriptSource" = "Inline"
    "Octopus.Action.Script.Syntax"       = "Bash"
    "Octopus.Action.Script.ScriptBody"   = "echo \"#{VariableA} #{VariableB}\""
  }
}

resource "octopusdeploy_process_step" "deployment_process_project_api_gateway_step5" {
  process_id          = octopusdeploy_process.deployment_process_project_api_gateway.id
  name                = "Step5"
  type                = "Octopus.Script"
  condition           = "Success"
  package_requirement = "LetOctopusDecide"
  start_trigger       = "StartAfterPrevious"
  is_disabled         = false
  is_required         = false
  worker_pool_id      = data.octopusdeploy_worker_pools.workerpool_default.worker_pools[0].id
  execution_properties = {
    "Octopus.Action.RunOnServer"         = "true"
    "Octopus.Action.Script.ScriptSource" = "Inline"
    "Octopus.Action.Script.Syntax"       = "Bash"
    "Octopus.Action.Script.ScriptBody"   = "echo \"#{VariableA} #{VariableB}\""
  }
}

resource "octopusdeploy_process_step" "deployment_process_project_api_gateway_step6" {
  process_id          = octopusdeploy_process.deployment_process_project_api_gateway.id
  name                = "Step6"
  type                = "Octopus.Script"
  condition           = "Success"
  package_requirement = "LetOctopusDecide"
  start_trigger       = "StartAfterPrevious"
  is_disabled         = false
  is_required         = false
  worker_pool_id      = data.octopusdeploy_worker_pools.workerpool_default.worker_pools[0].id
  execution_properties = {
    "Octopus.Action.RunOnServer"         = "true"
    "Octopus.Action.Script.ScriptSource" = "Inline"
    "Octopus.Action.Script.Syntax"       = "Bash"
    "Octopus.Action.Script.ScriptBody"   = "echo \"#{VariableA} #{VariableB}\""
  }
}

resource "octopusdeploy_process_step" "deployment_process_project_api_gateway_step7" {
  process_id          = octopusdeploy_process.deployment_process_project_api_gateway.id
  name                = "Step7"
  type                = "Octopus.Script"
  condition           = "Success"
  package_requirement = "LetOctopusDecide"
  start_trigger       = "StartAfterPrevious"
  is_disabled         = false
  is_required         = false
  worker_pool_id      = data.octopusdeploy_worker_pools.workerpool_default.worker_pools[0].id
  execution_properties = {
    "Octopus.Action.RunOnServer"         = "true"
    "Octopus.Action.Script.ScriptSource" = "Inline"
    "Octopus.Action.Script.Syntax"       = "Bash"
    "Octopus.Action.Script.ScriptBody"   = "echo \"#{VariableA} #{VariableB}\""
  }
}

resource "octopusdeploy_process_step" "deployment_process_project_api_gateway_step8" {
  process_id          = octopusdeploy_process.deployment_process_project_api_gateway.id
  name                = "Step8"
  type                = "Octopus.Script"
  condition           = "Success"
  package_requirement = "LetOctopusDecide"
  start_trigger       = "StartAfterPrevious"
  is_disabled         = false
  is_required         = false
  worker_pool_id      = data.octopusdeploy_worker_pools.workerpool_default.worker_pools[0].id
  execution_properties = {
    "Octopus.Action.RunOnServer"         = "true"
    "Octopus.Action.Script.ScriptSource" = "Inline"
    "Octopus.Action.Script.Syntax"       = "Bash"
    "Octopus.Action.Script.ScriptBody"   = "echo \"#{VariableA} #{VariableB}\""
  }
}

resource "octopusdeploy_process_step" "deployment_process_project_api_gateway_step9" {
  process_id          = octopusdeploy_process.deployment_process_project_api_gateway.id
  name                = "Step9"
  type                = "Octopus.Script"
  condition           = "Success"
  package_requirement = "LetOctopusDecide"
  start_trigger       = "StartAfterPrevious"
  is_disabled         = false
  is_required         = false
  worker_pool_id      = data.octopusdeploy_worker_pools.workerpool_default.worker_pools[0].id
  execution_properties = {
    "Octopus.Action.RunOnServer"         = "true"
    "Octopus.Action.Script.ScriptSource" = "Inline"
    "Octopus.Action.Script.Syntax"       = "Bash"
    "Octopus.Action.Script.ScriptBody"   = "echo \"#{VariableA} #{VariableB}\""
  }
}

resource "octopusdeploy_process_step" "deployment_process_project_api_gateway_step10" {
  process_id          = octopusdeploy_process.deployment_process_project_api_gateway.id
  name                = "Step10"
  type                = "Octopus.Script"
  condition           = "Success"
  package_requirement = "LetOctopusDecide"
  start_trigger       = "StartAfterPrevious"
  is_disabled         = false
  is_required         = false
  worker_pool_id      = data.octopusdeploy_worker_pools.workerpool_default.worker_pools[0].id
  execution_properties = {
    "Octopus.Action.RunOnServer"         = "true"
    "Octopus.Action.Script.ScriptSource" = "Inline"
    "Octopus.Action.Script.Syntax"       = "Bash"
    "Octopus.Action.Script.ScriptBody"   = "echo \"#{VariableA} #{VariableB}\""
  }
}

resource "octopusdeploy_process_step" "deployment_process_project_api_gateway_step11" {
  process_id          = octopusdeploy_process.deployment_process_project_api_gateway.id
  name                = "Step11"
  type                = "Octopus.Script"
  condition           = "Success"
  package_requirement = "LetOctopusDecide"
  start_trigger       = "StartAfterPrevious"
  is_disabled         = false
  is_required         = false
  worker_pool_id      = data.octopusdeploy_worker_pools.workerpool_default.worker_pools[0].id
  execution_properties = {
    "Octopus.Action.RunOnServer"         = "true"
    "Octopus.Action.Script.ScriptSource" = "Inline"
    "Octopus.Action.Script.Syntax"       = "Bash"
    "Octopus.Action.Script.ScriptBody"   = "echo \"#{VariableA} #{VariableB}\""
  }
}

resource "octopusdeploy_process_step" "deployment_process_project_api_gateway_step12" {
  process_id          = octopusdeploy_process.deployment_process_project_api_gateway.id
  name                = "Step12"
  type                = "Octopus.Script"
  condition           = "Success"
  package_requirement = "LetOctopusDecide"
  start_trigger       = "StartAfterPrevious"
  is_disabled         = false
  is_required         = false
  worker_pool_id      = data.octopusdeploy_worker_pools.workerpool_default.worker_pools[0].id
  execution_properties = {
    "Octopus.Action.RunOnServer"         = "true"
    "Octopus.Action.Script.ScriptSource" = "Inline"
    "Octopus.Action.Script.Syntax"       = "Bash"
    "Octopus.Action.Script.ScriptBody"   = "echo \"#{VariableA} #{VariableB}\""
  }
}

resource "octopusdeploy_process_step" "deployment_process_project_api_gateway_step13" {
  process_id          = octopusdeploy_process.deployment_process_project_api_gateway.id
  name                = "Step13"
  type                = "Octopus.Script"
  condition           = "Success"
  package_requirement = "LetOctopusDecide"
  start_trigger       = "StartAfterPrevious"
  is_disabled         = false
  is_required         = false
  worker_pool_id      = data.octopusdeploy_worker_pools.workerpool_default.worker_pools[0].id
  execution_properties = {
    "Octopus.Action.RunOnServer"         = "true"
    "Octopus.Action.Script.ScriptSource" = "Inline"
    "Octopus.Action.Script.Syntax"       = "Bash"
    "Octopus.Action.Script.ScriptBody"   = "echo \"#{VariableA} #{VariableB}\""
  }
}

resource "octopusdeploy_process_step" "deployment_process_project_api_gateway_step14" {
  process_id          = octopusdeploy_process.deployment_process_project_api_gateway.id
  name                = "Step14"
  type                = "Octopus.Script"
  condition           = "Success"
  package_requirement = "LetOctopusDecide"
  start_trigger       = "StartAfterPrevious"
  is_disabled         = false
  is_required         = false
  worker_pool_id      = data.octopusdeploy_worker_pools.workerpool_default.worker_pools[0].id
  execution_properties = {
    "Octopus.Action.RunOnServer"         = "true"
    "Octopus.Action.Script.ScriptSource" = "Inline"
    "Octopus.Action.Script.Syntax"       = "Bash"
    "Octopus.Action.Script.ScriptBody"   = "echo \"#{VariableA} #{VariableB}\""
  }
}

resource "octopusdeploy_process_step" "deployment_process_project_api_gateway_step15" {
  process_id          = octopusdeploy_process.deployment_process_project_api_gateway.id
  name                = "Step15"
  type                = "Octopus.Script"
  condition           = "Success"
  package_requirement = "LetOctopusDecide"
  start_trigger       = "StartAfterPrevious"
  is_disabled         = false
  is_required         = false
  worker_pool_id      = data.octopusdeploy_worker_pools.workerpool_default.worker_pools[0].id
  execution_properties = {
    "Octopus.Action.RunOnServer"         = "true"
    "Octopus.Action.Script.ScriptSource" = "Inline"
    "Octopus.Action.Script.Syntax"       = "Bash"
    "Octopus.Action.Script.ScriptBody"   = "echo \"#{VariableA} #{VariableB}\""
  }
}

resource "octopusdeploy_process_step" "deployment_process_project_api_gateway_step16" {
  process_id          = octopusdeploy_process.deployment_process_project_api_gateway.id
  name                = "Step16"
  type                = "Octopus.Script"
  condition           = "Success"
  package_requirement = "LetOctopusDecide"
  start_trigger       = "StartAfterPrevious"
  is_disabled         = false
  is_required         = false
  worker_pool_id      = data.octopusdeploy_worker_pools.workerpool_default.worker_pools[0].id
  execution_properties = {
    "Octopus.Action.RunOnServer"         = "true"
    "Octopus.Action.Script.ScriptSource" = "Inline"
    "Octopus.Action.Script.Syntax"       = "Bash"
    "Octopus.Action.Script.ScriptBody"   = "echo \"#{VariableA} #{VariableB}\""
  }
}

resource "octopusdeploy_process_step" "deployment_process_project_api_gateway_step17" {
  process_id          = octopusdeploy_process.deployment_process_project_api_gateway.id
  name                = "Step17"
  type                = "Octopus.Script"
  condition           = "Success"
  package_requirement = "LetOctopusDecide"
  start_trigger       = "StartAfterPrevious"
  is_disabled         = false
  is_required         = false
  worker_pool_id      = data.octopusdeploy_worker_pools.workerpool_default.worker_pools[0].id
  execution_properties = {
    "Octopus.Action.RunOnServer"         = "true"
    "Octopus.Action.Script.ScriptSource" = "Inline"
    "Octopus.Action.Script.Syntax"       = "Bash"
    "Octopus.Action.Script.ScriptBody"   = "echo \"#{VariableA} #{VariableB}\""
  }
}

resource "octopusdeploy_process_step" "deployment_process_project_api_gateway_step18" {
  process_id          = octopusdeploy_process.deployment_process_project_api_gateway.id
  name                = "Step18"
  type                = "Octopus.Script"
  condition           = "Success"
  package_requirement = "LetOctopusDecide"
  start_trigger       = "StartAfterPrevious"
  is_disabled         = false
  is_required         = false
  worker_pool_id      = data.octopusdeploy_worker_pools.workerpool_default.worker_pools[0].id
  execution_properties = {
    "Octopus.Action.RunOnServer"         = "true"
    "Octopus.Action.Script.ScriptSource" = "Inline"
    "Octopus.Action.Script.Syntax"       = "Bash"
    "Octopus.Action.Script.ScriptBody"   = "echo \"#{VariableA} #{VariableB}\""
  }
}

resource "octopusdeploy_process_step" "deployment_process_project_api_gateway_step19" {
  process_id          = octopusdeploy_process.deployment_process_project_api_gateway.id
  name                = "Step19"
  type                = "Octopus.Script"
  condition           = "Success"
  package_requirement = "LetOctopusDecide"
  start_trigger       = "StartAfterPrevious"
  is_disabled         = false
  is_required         = false
  worker_pool_id      = data.octopusdeploy_worker_pools.workerpool_default.worker_pools[0].id
  execution_properties = {
    "Octopus.Action.RunOnServer"         = "true"
    "Octopus.Action.Script.ScriptSource" = "Inline"
    "Octopus.Action.Script.Syntax"       = "Bash"
    "Octopus.Action.Script.ScriptBody"   = "echo \"#{VariableA} #{VariableB}\""
  }
}

resource "octopusdeploy_process_step" "deployment_process_project_api_gateway_step20" {
  process_id          = octopusdeploy_process.deployment_process_project_api_gateway.id
  name                = "Step20"
  type                = "Octopus.Script"
  condition           = "Success"
  package_requirement = "LetOctopusDecide"
  start_trigger       = "StartAfterPrevious"
  is_disabled         = false
  is_required         = false
  worker_pool_id      = data.octopusdeploy_worker_pools.workerpool_default.worker_pools[0].id
  execution_properties = {
    "Octopus.Action.RunOnServer"         = "true"
    "Octopus.Action.Script.ScriptSource" = "Inline"
    "Octopus.Action.Script.Syntax"       = "Bash"
    "Octopus.Action.Script.ScriptBody"   = "echo \"#{VariableA} #{VariableB}\""
  }
}

resource "octopusdeploy_process_step" "deployment_process_project_api_gateway_step21" {
  process_id          = octopusdeploy_process.deployment_process_project_api_gateway.id
  name                = "Step21"
  type                = "Octopus.Script"
  condition           = "Success"
  package_requirement = "LetOctopusDecide"
  start_trigger       = "StartAfterPrevious"
  is_disabled         = false
  is_required         = false
  worker_pool_id      = data.octopusdeploy_worker_pools.workerpool_default.worker_pools[0].id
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
    octopusdeploy_process_step.deployment_process_project_api_gateway_step1.id,
    octopusdeploy_process_step.deployment_process_project_api_gateway_step2.id,
    octopusdeploy_process_step.deployment_process_project_api_gateway_step3.id,
    octopusdeploy_process_step.deployment_process_project_api_gateway_step4.id,
    octopusdeploy_process_step.deployment_process_project_api_gateway_step5.id,
    octopusdeploy_process_step.deployment_process_project_api_gateway_step6.id,
    octopusdeploy_process_step.deployment_process_project_api_gateway_step7.id,
    octopusdeploy_process_step.deployment_process_project_api_gateway_step8.id,
    octopusdeploy_process_step.deployment_process_project_api_gateway_step9.id,
    octopusdeploy_process_step.deployment_process_project_api_gateway_step10.id,
    octopusdeploy_process_step.deployment_process_project_api_gateway_step11.id,
    octopusdeploy_process_step.deployment_process_project_api_gateway_step12.id,
    octopusdeploy_process_step.deployment_process_project_api_gateway_step13.id,
    octopusdeploy_process_step.deployment_process_project_api_gateway_step14.id,
    octopusdeploy_process_step.deployment_process_project_api_gateway_step15.id,
    octopusdeploy_process_step.deployment_process_project_api_gateway_step16.id,
    octopusdeploy_process_step.deployment_process_project_api_gateway_step17.id,
    octopusdeploy_process_step.deployment_process_project_api_gateway_step18.id,
    octopusdeploy_process_step.deployment_process_project_api_gateway_step19.id,
    octopusdeploy_process_step.deployment_process_project_api_gateway_step20.id,
    octopusdeploy_process_step.deployment_process_project_api_gateway_step21.id
  ]
}